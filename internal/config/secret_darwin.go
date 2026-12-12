package config

import (
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

const securityPath = "/usr/bin/security"

var keychainAccount = regexp.MustCompile(`^(token|profile-[0-9a-f]{64})$`)

type keychainStore struct{}

func newOSSecretStore() (secretStore, bool) {
	if _, err := exec.LookPath(securityPath); err != nil {
		return nil, false
	}
	return keychainStore{}, true
}

func (keychainStore) Name() string {
	return "keychain"
}

func (keychainStore) Get(service, account string) (string, error) {
	// #nosec G204 -- security is a fixed executable; service/account are passed as argv, not through a shell.
	cmd := exec.Command(securityPath, "find-generic-password", "-a", account, "-s", service, "-w")
	out, err := cmd.Output()
	if err != nil {
		if isKeychainNotFound(err) {
			return "", errSecretNotFound
		}
		return "", fmt.Errorf("read macOS Keychain token: %w", err)
	}
	return strings.TrimRight(string(out), "\r\n"), nil
}

func keychainWriteCommand(service, account, secret string) (*exec.Cmd, error) {
	if service != tokenService || !keychainAccount.MatchString(account) || secret == "" {
		return nil, errors.New("invalid Keychain entry")
	}
	// Interactive mode accepts one command per line. Encode the value as data.
	line := fmt.Sprintf("add-generic-password -a %s -s %s -U -X %x\n", account, service, secret)
	if len(line) >= 4096 {
		return nil, errors.New("token exceeds the macOS Keychain command limit")
	}
	cmd := exec.Command(securityPath, "-i")
	cmd.Stdin = strings.NewReader(line)
	return cmd, nil
}

func (store keychainStore) Set(service, account, secret string) error {
	cmd, err := keychainWriteCommand(service, account, secret)
	if err != nil {
		return err
	}
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("write macOS Keychain token: %w", err)
	}
	saved, err := store.Get(service, account)
	if err != nil {
		return err
	}
	if saved != secret {
		return errors.New("could not verify macOS Keychain write")
	}
	return nil
}

func (keychainStore) Delete(service, account string) error {
	// #nosec G204 -- security is a fixed executable; service/account are passed as argv, not through a shell.
	cmd := exec.Command(securityPath, "delete-generic-password", "-a", account, "-s", service)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if isKeychainNotFound(err) || strings.Contains(string(out), "could not be found") {
			return errSecretNotFound
		}
		return fmt.Errorf("delete macOS Keychain token: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func isKeychainNotFound(err error) bool {
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr) && exitErr.ExitCode() == 44
}
