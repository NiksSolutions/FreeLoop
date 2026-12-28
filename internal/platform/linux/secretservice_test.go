//go:build linux

package linux

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"

	"github.com/FinanceNik/Freeloop/internal/secrets"
	"github.com/FinanceNik/Freeloop/internal/secrets/secretstest"
)

// With no keyring the store says so, and never keeps a secret anywhere else.
func TestSecretServiceWithoutABus(t *testing.T) {
	s := &SecretService{Address: "unix:path=/nonexistent/freeloop-test-bus"}
	ref := secrets.Ref{Service: "freeloop-test", Account: "a"}
	for name, err := range map[string]error{
		"Set":    s.Set(ref, "v"),
		"Delete": s.Delete(ref),
		"Get":    func() error { _, err := s.Get(ref); return err }(),
	} {
		if !errors.Is(err, ErrNoSecretService) || !strings.Contains(err.Error(), "install and unlock GNOME Keyring or KWallet") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestBusAddressIsTheSessionBusVariable(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/x")
	if got := busAddress(); got != "unix:path=/x" {
		t.Errorf("got %q", got)
	}
}

// The tests below write to a real Secret Service (items under the services
// "freeloop-test" and "freeloop-test-vault", removed afterwards), so they run only when
// asked for. In the Linux image, make linux-test-keyring does:
//
//	dbus-run-session -- sh -c 'echo "" | gnome-keyring-daemon --unlock --components=secrets >/dev/null;
//	  FREELOOP_KEYRING_TEST=1 go test -count=1 -run "^TestSecretService" ./internal/platform/linux/'
//
// gnome-keyring-daemon --unlock creates the login keyring with an empty password and
// opens it, which a desktop session does at login. On a desktop: FREELOOP_KEYRING_TEST=1
// go test -run '^TestSecretService' ./internal/platform/linux/ (a locked keyring asks
// for its password).
func keyringTest(t *testing.T) *SecretService {
	if os.Getenv("FREELOOP_KEYRING_TEST") != "1" {
		t.Skip("set FREELOOP_KEYRING_TEST=1 to run against the Secret Service")
	}
	return NewSecretService()
}

func TestSecretService(t *testing.T) {
	secretstest.Run(t, keyringTest(t), "freeloop-test")
}

// Items hold the attributes that name them, so other tools find them too, and setting one
// again changes it rather than make a second.
func TestSecretServiceItemsCarryServiceAndAccount(t *testing.T) {
	s := keyringTest(t)
	ref := secrets.Ref{Service: "freeloop-test", Account: "providers/a b"}
	t.Cleanup(func() { s.Delete(ref) })
	for _, value := range []string{"k", "k2"} {
		if err := s.Set(ref, value); err != nil {
			t.Fatal(err)
		}
		if err := s.with(func(o *conn, coll dbus.ObjectPath) error {
			items, err := o.find(coll, ref)
			if err == nil && len(items) != 1 {
				t.Errorf("%d items after setting %q, want 1", len(items), value)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
}

// The vault on the real keyring, under a service of its own that it removes again.
func TestSecretServiceVault(t *testing.T) {
	secretstest.RunVault(t, keyringTest(t), "freeloop-test-vault")
}
