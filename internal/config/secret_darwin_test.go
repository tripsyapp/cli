package config

import (
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestKeychainWriteCommand(t *testing.T) {
	for _, account := range []string{tokenAccount, "profile-" + strings.Repeat("a", 64)} {
		const value = "example value\nwith spaces"
		cmd, err := keychainWriteCommand(tokenService, account, value)
		if err != nil {
			t.Fatal(err)
		}
		if len(cmd.Args) != 2 || cmd.Args[0] != "/usr/bin/security" || cmd.Args[1] != "-i" {
			t.Fatal("unexpected command arguments")
		}
		input, err := io.ReadAll(cmd.Stdin)
		want := fmt.Sprintf("add-generic-password -a %s -s %s -U -X %x\n", account, tokenService, value)
		if err != nil || string(input) != want || strings.Count(string(input), "\n") != 1 {
			t.Fatal("unexpected command input")
		}
	}
}

func TestKeychainWriteChecksInput(t *testing.T) {
	for _, account := range []string{"", "token extra", "token\n"} {
		if _, err := keychainWriteCommand(tokenService, account, "example"); err == nil {
			t.Error("expected invalid account")
		}
	}
	if _, err := keychainWriteCommand(tokenService, tokenAccount, strings.Repeat("a", 2048)); err == nil {
		t.Error("expected length error")
	}
}
