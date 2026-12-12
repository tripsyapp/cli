package config

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Credentials struct {
	Token   string `json:"token,omitempty"`
	BaseURL string `json:"base_url,omitempty"`
}

type Store struct {
	Dir         string
	AuthBackend string
	secrets     secretStore
}

var errSecretNotFound = errors.New("secret not found")

type secretStore interface {
	Name() string
	Get(service, account string) (string, error)
	Set(service, account, secret string) error
	Delete(service, account string) error
}

const (
	authBackendAuto     = "auto"
	authBackendFile     = "file"
	authBackendKeychain = "keychain"
	tokenService        = "tripsy-cli"
	tokenAccount        = "token"
)

func DefaultDir() string {
	if dir := os.Getenv("TRIPSY_CONFIG_DIR"); dir != "" {
		return dir
	}
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "tripsy-cli")
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ".tripsy-cli"
	}
	return filepath.Join(home, ".config", "tripsy-cli")
}

func NewStore(dir string) *Store {
	if dir == "" {
		dir = DefaultDir()
	}
	return &Store{Dir: dir, AuthBackend: os.Getenv("TRIPSY_AUTH_BACKEND")}
}

func (s *Store) CredentialsPath() string {
	return filepath.Join(s.Dir, "credentials.json")
}

func (s *Store) AuthBackendName() string {
	backend, secrets, err := s.resolveAuthBackend()
	if err != nil {
		return strings.TrimSpace(s.AuthBackend)
	}
	if secrets != nil {
		return secrets.Name()
	}
	return backend
}

func (s *Store) account(base string) string {
	dir, err := filepath.Abs(s.Dir)
	if err != nil {
		dir = filepath.Clean(s.Dir)
	}
	home, err := os.UserHomeDir()
	if err == nil && dir == filepath.Join(home, ".config", "tripsy-cli") && base == "" {
		return tokenAccount
	}
	return fmt.Sprintf("profile-%x", sha256.Sum256([]byte(dir+"\x00"+strings.TrimRight(base, "/"))))
}

func (s *Store) LoadCredentials() (Credentials, error) { return s.LoadForAPI("", "", false) }

// LoadForAPI resolves the selected profile before consulting the OS store.
func (s *Store) LoadForAPI(override, defaultBase string, explicitToken bool) (Credentials, error) {
	credentials, err := s.loadFileCredentials()
	if err != nil {
		return credentials, err
	}

	saved := credentials.BaseURL
	if saved == "" {
		saved = defaultBase
	}
	if explicitToken || (override != "" && strings.TrimRight(override, "/") != strings.TrimRight(saved, "/")) {
		credentials.Token = ""
		return credentials, nil
	}
	backend, secrets, err := s.resolveAuthBackend()
	if err != nil {
		return credentials, err
	}
	if backend == authBackendFile {
		return credentials, nil
	}

	token, err := secrets.Get(tokenService, s.account(credentials.BaseURL))
	if err == nil {
		if credentials.Token != "" {
			credentials.Token = ""
			if err := s.saveFileCredentials(credentials, false); err != nil {
				return credentials, err
			}
		}
		credentials.Token = token
		return credentials, nil
	}
	if !errors.Is(err, errSecretNotFound) {
		return credentials, err
	}
	if credentials.Token == "" {
		return credentials, nil
	}

	token = credentials.Token
	if err := secrets.Set(tokenService, s.account(credentials.BaseURL), token); err != nil {
		return credentials, fmt.Errorf("migrate token to %s: %w", secrets.Name(), err)
	}
	credentials.Token = ""
	if err := s.saveFileCredentials(credentials, false); err != nil {
		return credentials, err
	}
	credentials.Token = token
	return credentials, nil
}

func (s *Store) LoadNonSecretCredentials() (Credentials, error) {
	credentials, err := s.loadFileCredentials()
	if err != nil {
		return credentials, err
	}
	credentials.Token = ""
	return credentials, nil
}

func (s *Store) SaveCredentials(credentials Credentials) error {
	backend, secrets, err := s.resolveAuthBackend()
	if err != nil {
		return err
	}
	if backend == authBackendFile {
		return s.saveFileCredentials(credentials, true)
	}
	if credentials.Token != "" {
		if err := secrets.Set(tokenService, s.account(credentials.BaseURL), credentials.Token); err != nil {
			return err
		}
	}
	return s.saveFileCredentials(credentials, false)
}

func (s *Store) ClearCredentials() error {
	_, secrets, backendErr := s.resolveAuthBackend()
	if backendErr != nil {
		return backendErr
	}
	if secrets != nil {
		credentials, err := s.LoadNonSecretCredentials()
		if err != nil {
			return err
		}
		if err := secrets.Delete(tokenService, s.account(credentials.BaseURL)); err != nil && !errors.Is(err, errSecretNotFound) {
			return err
		}
	}
	err := os.Remove(s.CredentialsPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (s *Store) loadFileCredentials() (Credentials, error) {
	var credentials Credentials
	data, err := os.ReadFile(s.CredentialsPath())
	if errors.Is(err, os.ErrNotExist) {
		return credentials, nil
	}
	if err != nil {
		return credentials, err
	}
	if err := json.Unmarshal(data, &credentials); err != nil {
		return credentials, err
	}
	return credentials, nil
}

func (s *Store) saveFileCredentials(credentials Credentials, includeToken bool) error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	// #nosec G302 -- config directories require execute permission; credentials.json is written 0600 below.
	if err := os.Chmod(s.Dir, 0o700); err != nil {
		return err
	}
	if !includeToken {
		credentials.Token = ""
	}
	data, err := json.MarshalIndent(credentials, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	f, err := os.CreateTemp(s.Dir, ".credentials-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), s.CredentialsPath())
}

func (s *Store) resolveAuthBackend() (string, secretStore, error) {
	backend := strings.ToLower(strings.TrimSpace(s.AuthBackend))
	if backend == "" {
		backend = authBackendAuto
	}
	switch backend {
	case authBackendAuto:
		if secrets, ok := s.osSecretStore(); ok {
			return authBackendKeychain, secrets, nil
		}
		return authBackendFile, nil, nil
	case authBackendFile:
		return authBackendFile, nil, nil
	case authBackendKeychain:
		secrets, ok := s.osSecretStore()
		if !ok {
			return "", nil, errors.New("keychain auth backend is not available on this system")
		}
		return authBackendKeychain, secrets, nil
	default:
		return "", nil, fmt.Errorf("unsupported TRIPSY_AUTH_BACKEND %q; expected auto, keychain, or file", backend)
	}
}

func (s *Store) osSecretStore() (secretStore, bool) {
	if s.secrets != nil {
		return s.secrets, true
	}
	return newOSSecretStore()
}
