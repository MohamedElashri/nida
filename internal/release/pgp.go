package release

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const maxSignatureSize = 16 << 10

type pgpKey struct {
	gpg         string
	fingerprint string
	home        string
}

func openPGPKey(fingerprint string) (pgpKey, error) {
	fingerprint = strings.ToLower(fingerprint)
	if !isHex(fingerprint, 40) && !isHex(fingerprint, 64) {
		return pgpKey{}, errors.New("use a full OpenPGP primary key fingerprint")
	}
	gpg, err := exec.LookPath("gpg")
	if err != nil {
		return pgpKey{}, fmt.Errorf("OpenPGP release signing and verification require GnuPG (gpg): %w", err)
	}
	return pgpKey{gpg: gpg, fingerprint: strings.ToUpper(fingerprint)}, nil
}

// OpenSigner checks that GnuPG keeps the keyring outside the site tree.
func OpenSigner(ctx context.Context, siteRoot, fingerprint, siteURL, revision string) (*Signer, error) {
	site, err := parseSiteURL(siteURL)
	if err != nil {
		return nil, err
	}
	if revision != "" && !isHex(revision, 40) && !isHex(revision, 64) {
		return nil, errors.New("source revision must be a full lowercase Git commit ID")
	}
	key, err := openPGPKey(fingerprint)
	if err != nil {
		return nil, err
	}
	data, err := exec.CommandContext(ctx, "gpgconf", "--list-dirs", "homedir").Output()
	if err != nil {
		return nil, fmt.Errorf("locate the GnuPG home with gpgconf: %w", err)
	}
	key.home = strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
	if !filepath.IsAbs(key.home) {
		return nil, errors.New("gpgconf did not return an absolute GnuPG home directory")
	}
	if err := checkKeyringLocation(siteRoot, key.home); err != nil {
		return nil, err
	}
	return &Signer{key: key, site: site.String(), revision: revision}, nil
}

func checkKeyringLocation(siteRoot, home string) error {
	root, err := os.Stat(siteRoot)
	if err != nil {
		return err
	}
	dir, err := filepath.EvalSymlinks(home)
	if err != nil {
		return fmt.Errorf("open GnuPG home: %w", err)
	}
	for {
		info, err := os.Stat(dir)
		if err != nil {
			return err
		}
		if os.SameFile(root, info) {
			return errors.New("keep the GnuPG home outside the site root")
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
	}
}

func (key pgpKey) command(ctx context.Context, args ...string) *exec.Cmd {
	options := []string{"--no-options"}
	if key.home != "" {
		options = append(options, "--homedir", key.home)
	}
	return exec.CommandContext(ctx, key.gpg, append(options, args...)...)
}

func (key pgpKey) sign(ctx context.Context, body []byte) ([]byte, error) {
	cmd := key.command(ctx, "--local-user", key.fingerprint, "--no-textmode", "--output", "-", "--detach-sign")
	cmd.Stdin = bytes.NewReader(body)
	signature, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return nil, fmt.Errorf("sign release with GnuPG: %s", strings.TrimSpace(string(exit.Stderr)))
		}
		return nil, fmt.Errorf("sign release with GnuPG: %w", err)
	}
	if len(signature) > maxSignatureSize {
		return nil, errors.New("OpenPGP release signature exceeds 16 KiB")
	}
	// Verify the result before publishing, including that the requested
	// fingerprint identifies the primary key when GnuPG uses a signing subkey.
	if err := key.verify(ctx, body, signature); err != nil {
		return nil, fmt.Errorf("verify new release signature: %w", err)
	}
	return signature, nil
}

func (key pgpKey) verify(ctx context.Context, body, signature []byte) error {
	file, err := os.CreateTemp("", "nida-release-*.sig")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(signature)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	cmd := key.command(ctx, "--batch", "--no-tty", "--no-auto-key-import", "--no-auto-key-retrieve", "--disable-dirmngr",
		"--status-fd", "1", "--verify", file.Name(), "-")
	cmd.Stdin = bytes.NewReader(body)
	status, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || ctx.Err() != nil {
			return fmt.Errorf("verify release with GnuPG: %w", err)
		}
	}
	if err != nil || !validPGPSignature(string(status), key.fingerprint) {
		return errors.New("release signature is invalid for the supplied OpenPGP primary key fingerprint (check that the trusted public key is imported)")
	}
	return nil
}

func validPGPSignature(status, fingerprint string) bool {
	var good, valid bool
	for line := range strings.SplitSeq(status, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "[GNUPG:]" {
			continue
		}
		switch fields[1] {
		case "GOODSIG":
			if good {
				return false
			}
			good = true
		case "VALIDSIG":
			// Class 00 signs the exact bytes. Pin the primary fingerprint
			// that GnuPG reports separately from the signing fingerprint.
			if valid || len(fields) < 12 || fields[10] != "00" || !strings.EqualFold(fields[11], fingerprint) {
				return false
			}
			valid = true
		case "BADSIG", "ERRSIG", "EXPSIG", "EXPKEYSIG", "REVKEYSIG":
			return false
		}
	}
	return good && valid
}
