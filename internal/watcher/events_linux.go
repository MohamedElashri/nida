//go:build linux

package watcher

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

func runEventWatcher(ctx context.Context, opts Options) error {
	fd, err := syscall.InotifyInit1(syscall.IN_CLOEXEC | syscall.IN_NONBLOCK)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), "inotify")
	defer file.Close()
	// Inotify supports the runtime poller on Linux. A read deadline lets us
	// wake the reader on shutdown without closing a descriptor it may be using.
	if err := file.SetReadDeadline(time.Time{}); err != nil {
		return err
	}

	absSiteRoot, err := filepath.Abs(opts.SiteRoot)
	if err != nil {
		return fmt.Errorf("resolve site root %q: %w", opts.SiteRoot, err)
	}
	outputRoot, err := resolveOutputRoot(absSiteRoot, opts.OutputDir)
	if err != nil {
		return err
	}

	watches := map[int]string{}
	dirs := map[string]int{}
	addWatch := func(dir string) error {
		dir = filepath.Clean(dir)
		if shouldSkipPath(dir, outputRoot) {
			return nil
		}
		if _, ok := dirs[dir]; ok {
			return nil
		}
		mask := uint32(syscall.IN_CREATE | syscall.IN_MODIFY | syscall.IN_DELETE | syscall.IN_DELETE_SELF | syscall.IN_MOVE_SELF | syscall.IN_MOVED_FROM | syscall.IN_MOVED_TO | syscall.IN_ATTRIB | syscall.IN_CLOSE_WRITE)
		wd, err := syscall.InotifyAddWatch(fd, dir, mask)
		if err != nil {
			return err
		}
		watches[wd] = dir
		dirs[dir] = wd
		return nil
	}

	if err := filepath.WalkDir(absSiteRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() {
			return nil
		}
		if shouldSkipPath(path, outputRoot) {
			return fs.SkipDir
		}
		return addWatch(path)
	}); err != nil {
		return err
	}

	if opts.OnReady != nil {
		opts.OnReady()
	}
	type fileChange struct {
		path string
		mask uint32
	}
	events := make(chan fileChange, 128)
	errorsCh := make(chan error, 1)

	// The reader must stop before fd is closed: a new watcher may get the
	// same descriptor number, and a reader left running would steal its
	// events.
	readerCtx, stopReader := context.WithCancel(ctx)
	readerDone := make(chan struct{})
	defer func() {
		stopReader()
		_ = file.SetReadDeadline(time.Now())
		<-readerDone
	}()

	// send reports a changed path relative to the site root, and returns
	// false once the watcher is stopping.
	send := func(fullPath string, mask uint32) bool {
		rel, err := filepath.Rel(absSiteRoot, fullPath)
		if err != nil {
			return true
		}
		rel = filepath.ToSlash(rel)
		if rel == "." || strings.HasPrefix(rel, "../") || shouldSkipPath(fullPath, outputRoot) {
			return true
		}
		select {
		case events <- fileChange{rel, mask}:
			return true
		case <-readerCtx.Done():
			return false
		}
	}

	go func() {
		defer close(readerDone)
		buf := make([]byte, 64*1024)
		for readerCtx.Err() == nil {
			n, readErr := file.Read(buf)
			if readErr != nil {
				if readerCtx.Err() == nil {
					select {
					case errorsCh <- readErr:
					default:
					}
				}
				return
			}

			offset := 0
			for offset < n {
				raw := (*syscall.InotifyEvent)(unsafe.Pointer(&buf[offset]))
				offset += syscall.SizeofInotifyEvent
				nameBytes := buf[offset : offset+int(raw.Len)]
				offset += int(raw.Len)
				name := strings.TrimRight(string(nameBytes), "\x00")

				if raw.Mask&syscall.IN_Q_OVERFLOW != 0 {
					errorsCh <- errEventOverflow
					return
				}

				if watches[int(raw.Wd)] == absSiteRoot &&
					raw.Mask&(syscall.IN_MOVE_SELF|syscall.IN_DELETE_SELF|syscall.IN_UNMOUNT|syscall.IN_IGNORED) != 0 {
					// There is no parent watch to discover the replacement root.
					errorsCh <- fmt.Errorf("watched site root %q moved or was removed", absSiteRoot)
					return
				}

				if raw.Mask&syscall.IN_IGNORED != 0 {
					// The directory was deleted or unwatched; forget it so a
					// directory created at the same path is watched again.
					if dir, ok := watches[int(raw.Wd)]; ok {
						delete(watches, int(raw.Wd))
						if dirs[dir] == int(raw.Wd) {
							delete(dirs, dir)
						}
					}
					continue
				}

				dir, ok := watches[int(raw.Wd)]
				if !ok {
					continue
				}
				fullPath := dir
				if name != "" {
					fullPath = filepath.Join(dir, name)
				}

				if raw.Mask&syscall.IN_ISDIR != 0 {
					switch {
					case raw.Mask&(syscall.IN_CREATE|syscall.IN_MOVED_TO) != 0:
						// A directory moved in arrives with its files and
						// subdirectories, which send no events of their own,
						// and files created in a new directory before its
						// watch is added send none either. Each directory is
						// watched before it is listed, so every file is
						// either reported here or sends its own event.
						walkErr := filepath.WalkDir(fullPath, func(path string, d fs.DirEntry, err error) error {
							if err != nil {
								if os.IsNotExist(err) {
									return nil
								}
								return err
							}
							if shouldSkipPath(path, outputRoot) {
								if d.IsDir() {
									return fs.SkipDir
								}
								return nil
							}
							if d.IsDir() {
								err := addWatch(path)
								if os.IsNotExist(err) {
									return fs.SkipDir
								}
								return err
							}
							if !send(path, syscall.IN_MODIFY) {
								return fs.SkipAll
							}
							return nil
						})
						if readerCtx.Err() != nil {
							return
						}
						if walkErr != nil {
							errorsCh <- fmt.Errorf("watch new directory %q: %w", fullPath, walkErr)
							return
						}
					case raw.Mask&syscall.IN_MOVED_FROM != 0:
						// A directory moved out stays watched where it went.
						// Forget it now, not when IN_IGNORED arrives, so a
						// directory moved or created at the same path in
						// the meantime is watched.
						for path, wd := range dirs {
							if path == fullPath || strings.HasPrefix(path, fullPath+string(filepath.Separator)) {
								_, _ = syscall.InotifyRmWatch(fd, uint32(wd))
								delete(dirs, path)
								delete(watches, wd)
							}
						}
					case raw.Mask&syscall.IN_DELETE == 0:
						continue
					}
				}

				if !send(fullPath, raw.Mask) {
					return
				}
			}
		}
	}()

	// CloseWrite and atomic renames let completed saves use a short debounce.
	// An open writer still gets the longer fallback so a file that stays open
	// continues to trigger reloads.
	const (
		settledDelay = 25 * time.Millisecond
		openDelay    = 150 * time.Millisecond
	)
	pending := map[string]bool{}
	open := 0
	timer := time.NewTimer(openDelay)
	timer.Stop()
	defer timer.Stop()
	var debounce <-chan time.Time

	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-errorsCh:
			return err
		case event := <-events:
			wasOpen := pending[event.path]
			isOpen := wasOpen
			switch {
			case event.mask&(syscall.IN_CLOSE_WRITE|syscall.IN_MOVED_TO|syscall.IN_MOVED_FROM|syscall.IN_DELETE) != 0:
				isOpen = false
			case event.mask&(syscall.IN_CREATE|syscall.IN_MODIFY) != 0:
				isOpen = true
			}
			if isOpen && !wasOpen {
				open++
			} else if !isOpen && wasOpen {
				open--
			}
			pending[event.path] = isOpen
			delay := settledDelay
			if open > 0 {
				delay = openDelay
			}
			timer.Reset(delay)
			debounce = timer.C
		case <-debounce:
			changed := make([]string, 0, len(pending))
			for path := range pending {
				changed = append(changed, path)
			}
			sort.Strings(changed)
			clear(pending)
			open = 0
			debounce = nil
			opts.OnChange(changed)
		}
	}
}
