package network

import (
	"errors"
	"sync"

	"github.com/zalando/go-keyring"
)

const (
	// keyringService names this app's credential entry inside the OS keychain.
	keyringService = "gzjjjfree-practice"
	// keyringUser namespaces the single credential blob (access + refresh token).
	keyringUser = "user_token"
)

// errKeyringUnavailable signals that no usable OS keychain exists in this
// process (unsupported platform such as Android, missing Secret Service,
// session-bus failure, or a refused unlock prompt). Callers fall back to the
// encrypted token file in that case.
var errKeyringUnavailable = errors.New("OS keychain unavailable")

var (
	keyringProbeOnce sync.Once
	keyringProbeVal  bool
)

// keyringProbe caches, once per process, whether the OS keychain can be used.
// Probing with a Get for our own entry is cheap and doubles as the first real
// lookup: success or ErrNotFound proves the backend works; any other error
// (unsupported platform, no Secret Service, bus failure, refused unlock) means
// the process must run file-only.
func keyringProbe() bool {
	keyringProbeOnce.Do(func() {
		_, err := keyring.Get(keyringService, keyringUser)
		switch {
		case err == nil, errors.Is(err, keyring.ErrNotFound):
			keyringProbeVal = true
		default:
			keyringProbeVal = false
		}
	})
	return keyringProbeVal
}

// secretBackend abstracts an OS-level secret store (keychain). A nil
// TokenStorage.secrets disables keychain use entirely — unit tests construct
// TokenStorage directly to stay off the real keyring.
type secretBackend interface {
	Get(service, user string) (string, error)
	Set(service, user string, value string) error
	Delete(service, user string) error
}

// osKeyringBackend stores secrets in the OS keychain via go-keyring:
// Secret Service (D-Bus) on Linux, Keychain on macOS, Credential Manager on
// Windows. Keychain entries are protected by the OS itself (login password,
// per-app ACLs), unlike the machine-id-derived file envelope in auth.go,
// which is obfuscation-grade only.
type osKeyringBackend struct{}

var _ secretBackend = osKeyringBackend{}

func (osKeyringBackend) Get(service, user string) (string, error) {
	if !keyringProbe() {
		return "", errKeyringUnavailable
	}
	return keyring.Get(service, user)
}

func (osKeyringBackend) Set(service, user, value string) error {
	if !keyringProbe() {
		return errKeyringUnavailable
	}
	return keyring.Set(service, user, value)
}

func (osKeyringBackend) Delete(service, user string) error {
	if !keyringProbe() {
		return errKeyringUnavailable
	}
	return keyring.Delete(service, user)
}

// keyringDeleteBenign reports whether a Delete error means "nothing stored /
// no keychain on this platform" rather than a real failure worth surfacing.
func keyringDeleteBenign(err error) bool {
	return errors.Is(err, errKeyringUnavailable) ||
		errors.Is(err, keyring.ErrNotFound) ||
		errors.Is(err, keyring.ErrUnsupportedPlatform)
}
