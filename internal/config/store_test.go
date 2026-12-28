package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeSecretStore struct {
	values map[string]string
	reads  int
}

func (f *fakeSecretStore) Name() string {
	return "keychain"
}

func (f *fakeSecretStore) Get(service, account string) (string, error) {
	f.reads++
	value, ok := f.values[service+"/"+account]
	if !ok {
		return "", errSecretNotFound
	}
	return value, nil
}

func (f *fakeSecretStore) Set(service, account, secret string) error {
	f.values[service+"/"+account] = secret
	return nil
}

func (f *fakeSecretStore) Delete(service, account string) error {
	key := service + "/" + account
	if _, ok := f.values[key]; !ok {
		return errSecretNotFound
	}
	delete(f.values, key)
	return nil
}

func TestCredentialsRoundTrip(t *testing.T) {
	t.Setenv("TRIPSY_AUTH_BACKEND", "file")
	store := NewStore(t.TempDir())
	in := Credentials{Token: "token", BaseURL: "https://example.com"}

	if err := store.SaveCredentials(in); err != nil {
		t.Fatal(err)
	}
	out, err := store.LoadForAPI("", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if out != in {
		t.Fatalf("credentials = %#v, want %#v", out, in)
	}

	if err := store.ClearCredentials(); err != nil {
		t.Fatal(err)
	}
	out, err = store.LoadForAPI("", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Token != "" || out.BaseURL != "" {
		t.Fatalf("credentials after clear = %#v, want empty", out)
	}
}

func TestSaveCredentialsRepairsFilePermissions(t *testing.T) {
	t.Setenv("TRIPSY_AUTH_BACKEND", "file")
	store := NewStore(t.TempDir())
	if err := os.WriteFile(store.CredentialsPath(), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(store.Dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(store.CredentialsPath(), 0o640); err != nil {
		t.Fatal(err)
	}

	if err := store.SaveCredentials(Credentials{Token: "token"}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(store.CredentialsPath())
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("credentials mode = %#o, want 0600", got)
	}
	dirInfo, err := os.Stat(store.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := dirInfo.Mode().Perm(); got != 0o700 {
		t.Fatalf("config dir mode = %#o, want 0700", got)
	}
}

func TestKeychainBackendStoresTokenOutsideCredentialsFile(t *testing.T) {
	secrets := &fakeSecretStore{values: map[string]string{}}
	store := &Store{Dir: t.TempDir(), AuthBackend: "keychain", secrets: secrets}

	in := Credentials{Token: "secret-token", BaseURL: "https://example.com"}
	if err := store.SaveCredentials(in); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(store.CredentialsPath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "secret-token") {
		t.Fatalf("credentials file contains token: %s", raw)
	}
	out, err := store.LoadForAPI("", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if out != in {
		t.Fatalf("credentials = %#v, want %#v", out, in)
	}
}

func TestLoadNonSecretCredentialsDoesNotReadStoredToken(t *testing.T) {
	secrets := &fakeSecretStore{values: map[string]string{}}
	store := &Store{Dir: t.TempDir(), AuthBackend: "keychain", secrets: secrets}
	key := tokenService + "/" + store.account("https://example.com")
	secrets.values[key] = "secret-token"
	if err := store.saveFileCredentials(Credentials{Token: "legacy-token", BaseURL: "https://example.com"}, true); err != nil {
		t.Fatal(err)
	}

	out, err := store.LoadNonSecretCredentials()
	if err != nil {
		t.Fatal(err)
	}
	if out.Token != "" {
		t.Fatalf("Token = %q, want empty", out.Token)
	}
	if out.BaseURL != "https://example.com" {
		t.Fatalf("BaseURL = %q, want https://example.com", out.BaseURL)
	}
	if secrets.reads != 0 || secrets.values[key] != "secret-token" {
		t.Fatal("non-secret load accessed the keychain")
	}
}

func TestLoadForAPIMigratesLegacyTokenToKeychain(t *testing.T) {
	dir := t.TempDir()
	legacy := &Store{Dir: dir, AuthBackend: "file"}
	if err := legacy.SaveCredentials(Credentials{Token: "legacy-token", BaseURL: "https://example.com"}); err != nil {
		t.Fatal(err)
	}

	secrets := &fakeSecretStore{values: map[string]string{}}
	store := &Store{Dir: dir, AuthBackend: "keychain", secrets: secrets}
	out, err := store.LoadForAPI("", "", false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Token != "legacy-token" || out.BaseURL != "https://example.com" {
		t.Fatalf("credentials = %#v, want migrated legacy token", out)
	}
	raw, err := os.ReadFile(store.CredentialsPath())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "legacy-token") {
		t.Fatalf("credentials file still contains migrated token: %s", raw)
	}
	if got := secrets.values[tokenService+"/"+store.account("https://example.com")]; got != "legacy-token" {
		t.Fatalf("keychain token = %q, want legacy-token", got)
	}
}

func TestClearCredentialsDeletesKeychainTokenAndFile(t *testing.T) {
	secrets := &fakeSecretStore{values: map[string]string{}}
	store := &Store{Dir: t.TempDir(), AuthBackend: "keychain", secrets: secrets}
	if err := store.SaveCredentials(Credentials{Token: "secret-token", BaseURL: "https://example.com"}); err != nil {
		t.Fatal(err)
	}

	if err := store.ClearCredentials(); err != nil {
		t.Fatal(err)
	}
	if _, ok := secrets.values[tokenService+"/"+store.account("https://example.com")]; ok {
		t.Fatal("keychain token was not deleted")
	}
	if _, err := os.Stat(store.CredentialsPath()); !os.IsNotExist(err) {
		t.Fatalf("credentials file stat error = %v, want not exist", err)
	}
}

func TestProfileSelection(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	secrets := &fakeSecretStore{values: map[string]string{tokenService + "/" + tokenAccount: "existing"}}
	standard := &Store{Dir: filepath.Join(home, ".config", "tripsy-cli"), AuthBackend: "keychain", secrets: secrets}
	profile := &Store{Dir: t.TempDir(), AuthBackend: "keychain", secrets: secrets}
	if got, err := standard.LoadForAPI("", "", false); err != nil || got.Token != "existing" {
		t.Fatal("default profile should keep its entry")
	}
	if got, err := profile.LoadForAPI("", "", false); err != nil || got.Token != "" {
		t.Fatal("expected a separate profile")
	}
	if err := profile.SaveCredentials(Credentials{Token: "example", BaseURL: "https://api.test"}); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		base           string
		explicit, want bool
	}{
		{"https://api.test/", false, true}, {"https://other.test", false, false}, {"", true, false},
	} {
		got, err := profile.LoadForAPI(tt.base, "https://default.test", tt.explicit)
		if err != nil || (got.Token != "") != tt.want {
			t.Error("unexpected credential selection")
		}
	}
	if err := profile.ClearCredentials(); err != nil {
		t.Fatal(err)
	}
	if got, err := standard.LoadForAPI("", "", false); err != nil || got.Token != "existing" {
		t.Fatal("default entry changed")
	}
}
