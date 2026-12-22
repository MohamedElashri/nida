// Package testgpg provides isolated GnuPG keyrings for release tests.
package testgpg

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func NewHome(t *testing.T) string {
	t.Helper()
	for _, program := range []string{"gpg", "gpgconf"} {
		if _, err := exec.LookPath(program); err != nil {
			t.Skipf("%s is needed for OpenPGP integration tests: %v", program, err)
		}
	}
	home := t.TempDir()
	if err := os.Chmod(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GNUPGHOME", home)
	t.Cleanup(func() {
		_ = exec.Command("gpgconf", "--homedir", home, "--kill", "all").Run()
	})
	return home
}

func GenerateKey(t *testing.T, uid string) string {
	t.Helper()
	Run(t, nil, "--pinentry-mode", "loopback", "--passphrase", "", "--quick-generate-key", uid, "ed25519", "cert", "0")
	keys := Run(t, nil, "--with-colons", "--list-keys", uid)
	for line := range strings.SplitSeq(string(keys), "\n") {
		fields := strings.Split(line, ":")
		if len(fields) > 9 && fields[0] == "fpr" {
			fingerprint := fields[9]
			Run(t, nil, "--pinentry-mode", "loopback", "--passphrase", "", "--quick-add-key", fingerprint, "ed25519", "sign", "0")
			return fingerprint
		}
	}
	t.Fatal("GnuPG did not report the generated key's fingerprint")
	return ""
}

func Run(t *testing.T, input []byte, args ...string) []byte {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "gpg", append([]string{"--no-options", "--batch"}, args...)...)
	cmd.Stdin = bytes.NewReader(input)
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			t.Fatalf("gpg command failed: %v\n%s", err, exit.Stderr)
		}
		t.Fatal(err)
	}
	return out
}
