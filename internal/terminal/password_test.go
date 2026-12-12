package terminal

import (
	"os"
	"strings"
	"testing"
)

func TestReadPasswordFromNonTerminalReader(t *testing.T) {
	password, hidden, err := ReadPassword(strings.NewReader("secret\n"))
	if err != nil {
		t.Fatal(err)
	}
	if hidden {
		t.Fatal("hidden = true, want false for non-terminal reader")
	}
	if password != "secret" {
		t.Fatalf("password = %q, want secret", password)
	}
}

func TestReadPasswordPreservesWhitespaceExceptLineEnding(t *testing.T) {
	password, hidden, err := ReadPassword(strings.NewReader(" secret pass \r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if hidden {
		t.Fatal("hidden = true, want false for non-terminal reader")
	}
	if password != " secret pass " {
		t.Fatalf("password = %q, want surrounding spaces preserved", password)
	}
}

func TestReadPasswordPipe(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, err := w.WriteString("  example  "); err != nil {
		t.Fatal(err)
	}
	w.Close()
	got, hidden, err := ReadPassword(r)
	if err != nil || hidden || got != "  example  " {
		t.Fatalf("unexpected pipe read, hidden=%t, err=%v", hidden, err)
	}
}

func TestReadPasswordClosedFile(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "input")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, _, err := ReadPassword(f); err == nil {
		t.Fatal("expected read error")
	}
}
