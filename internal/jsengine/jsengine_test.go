package jsengine

import (
	"bytes"
	"compress/gzip"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/MohamedElashri/nida/third_party/goja"
)

// libSource returns lib gzipped, as NewPool expects.
func libSource(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	if _, err := w.Write([]byte(lib)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

const lib = `var lib = {
  echo: function (s) { return "<" + s + ">"; },
  fail: function () { var e = new Error("bad input"); e.name = "LibError"; e.line = 3; throw e; },
  spin: function () { for (;;) {} }
};`

func TestPoolCallsEntryAndReportsThrownValues(t *testing.T) {
	pool := NewPool("lib", libSource(t), "lib.echo")
	var got string
	err := pool.Run(func(vm *VM) error {
		v, err := vm.Entry(goja.Undefined(), vm.ToValue("x"))
		if err == nil {
			got = v.String()
		}
		return err
	})
	if err != nil || got != "<x>" {
		t.Fatalf("got %q, %v", got, err)
	}

	err = NewPool("lib", libSource(t), "lib.fail").Run(func(vm *VM) error {
		_, err := vm.Entry(goja.Undefined())
		return err
	})
	thrown := Thrown(err)
	if thrown == nil || String(thrown, "name") != "LibError" || Int(thrown, "line") != 3 || String(thrown, "missing") != "" {
		t.Fatalf("unexpected thrown value from %v", err)
	}
}

func TestPoolRejectsMissingEntry(t *testing.T) {
	err := NewPool("lib", libSource(t), "lib.nope").Run(func(*VM) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "lib.nope") {
		t.Fatalf("expected a missing-entry error, got %v", err)
	}
}

func TestPoolInterruptsLongCalls(t *testing.T) {
	defer func(old time.Duration) { timeout = old }(timeout)
	timeout = 50 * time.Millisecond
	pool := NewPool("lib", libSource(t), "lib.spin")
	// More timeouts than the pool has runtimes: each interrupted runtime is
	// dropped, and its slot must be freed for a new one.
	for range cap(pool.slots) + 1 {
		err := pool.Run(func(vm *VM) error {
			_, err := vm.Entry(goja.Undefined())
			return err
		})
		if !errors.Is(err, ErrTimeout) {
			t.Fatalf("expected a timeout, got %v", err)
		}
	}
	if err := pool.Run(func(vm *VM) error { _, err := vm.RunString("1"); return err }); err != nil {
		t.Fatalf("pool unusable after timeouts: %v", err)
	}
}

func TestJavaScriptIntegerConversions(t *testing.T) {
	vm := goja.New()
	for _, tt := range []struct {
		name string
		js   string
		want string
	}{
		{"signed byte", `new Int8Array(["255", "-129", "1.9", "1e20"]).join()`, "-1,127,1,0"},
		{"unsigned byte", `new Uint8Array(["256", "-1", "-1.9", "1e20"]).join()`, "0,255,255,0"},
		{"signed short", `new Int16Array(["65535", "-32769", "1e20"]).join()`, "-1,32767,0"},
		{"unsigned short", `new Uint16Array(["65536", "-1", "1e20"]).join()`, "0,65535,0"},
		{"signed word", `new Int32Array(["4294967295", "-2147483649", "1e20"]).join()`, "-1,2147483647,1661992960"},
		{"unsigned word", `new Uint32Array(["4294967296", "-1", "1e20"]).join()`, "0,4294967295,1661992960"},
		{"max code point", `String.fromCodePoint("1114111").codePointAt(0)`, "1114111"},
		{"invalid code points", `["-1", "1114112", "65.5", "4294967361", "NaN", "Infinity"].every(function (value) {
			try { String.fromCodePoint(value); } catch (error) { return error instanceof RangeError; }
			return false;
		})`, "true"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := vm.RunString(tt.js)
			if err != nil {
				t.Fatal(err)
			}
			if got.String() != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}
