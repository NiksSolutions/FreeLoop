package secrets

import (
	"errors"
	"testing"
)

// countingStore is a keyring that counts what is asked of it and can fail on demand.
type countingStore struct {
	*Memory
	gets, sets        int
	denied, failWrite bool
}

var errDenied = errors.New("denied")

func newStore() *countingStore { return &countingStore{Memory: NewMemory()} }

func (s *countingStore) Get(ref Ref) (string, error) {
	s.gets++
	if s.denied {
		return "", errDenied
	}
	return s.Memory.Get(ref)
}

func (s *countingStore) Set(ref Ref, value string) error {
	s.sets++
	if s.failWrite {
		return errors.New("write failed")
	}
	return s.Memory.Set(ref, value)
}

func set(t *testing.T, v *Vault, account, value string) {
	t.Helper()
	if err := v.Set(Ref{"app", account}, value); err != nil {
		t.Fatal(err)
	}
}

func want(t *testing.T, v *Vault, account, value string) {
	t.Helper()
	got, err := v.Get(Ref{"app", account})
	if err != nil || got != value {
		t.Fatalf("%s: got %q, %v, want %q", account, got, err, value)
	}
}

// Every secret is in the one item, which a start reads once.
func TestVaultIsOneItemReadOnce(t *testing.T) {
	s := newStore()
	v := NewVault(s, "app")
	values := map[string]string{"a": "1", "b/c": "2", "bin": "\xff\x00"}
	for account, value := range values {
		set(t, v, account, value)
	}
	if len(s.m) != 1 {
		t.Fatalf("%d items in the store, want 1", len(s.m))
	}
	s.gets = 0
	again := NewVault(s, "app")
	for account, value := range values {
		want(t, again, account, value)
	}
	if s.gets != 1 {
		t.Fatalf("%d reads, want 1", s.gets)
	}
}

// A vault that cannot be read must not be replaced by an empty one: that is every secret.
func TestVaultNeverOverwritesWhatItCannotRead(t *testing.T) {
	s := newStore()
	set(t, NewVault(s, "app"), "a", "1")
	s.denied, s.sets = true, 0
	v := NewVault(s, "app")
	if err := v.Set(Ref{"app", "b"}, "2"); !errors.Is(err, errDenied) {
		t.Fatalf("set with the vault denied: %v", err)
	}
	if _, err := v.Get(Ref{"app", "a"}); !errors.Is(err, errDenied) {
		t.Fatalf("get with the vault denied: %v", err)
	}
	if s.sets != 0 {
		t.Fatalf("%d writes", s.sets)
	}
	// It reads again when asked again, so a moment's failure does not stick.
	s.denied = false
	want(t, v, "a", "1")

	damaged := NewMemory()
	damaged.Set(Ref{"app", VaultAccount}, "not json")
	if err := NewVault(damaged, "app").Set(Ref{"app", "c"}, "3"); err == nil {
		t.Fatal("set on a damaged vault")
	}
	if got, _ := damaged.Get(Ref{"app", VaultAccount}); got != "not json" {
		t.Fatalf("the damaged vault became %q", got)
	}
}

// What could not be written is not there for the rest of the run either.
func TestVaultForgetsWhatItCouldNotWrite(t *testing.T) {
	s := newStore()
	v := NewVault(s, "app")
	set(t, v, "a", "1")
	s.failWrite = true
	if v.Set(Ref{"app", "a"}, "2") == nil || v.Delete(Ref{"app", "a"}) == nil {
		t.Fatal("no error")
	}
	want(t, v, "a", "1")
}

func TestVaultRefusesToHandOutItself(t *testing.T) {
	v := NewVault(NewMemory(), "app")
	set(t, v, "a", "secret")
	ref := Ref{"app", VaultAccount}
	if got, err := v.Get(ref); !errors.Is(err, ErrNotFound) || got != "" {
		t.Fatalf("got %q, %v", got, err)
	}
	if v.Set(ref, "x") == nil || v.Delete(ref) == nil {
		t.Fatal("the vault item can be changed by reference")
	}
	want(t, v, "a", "secret")
}

func TestVaultLeavesOtherServicesAlone(t *testing.T) {
	s := NewMemory()
	v := NewVault(s, "app")
	ref := Ref{"other", VaultAccount}
	if err := v.Set(ref, "x"); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Get(ref); err != nil || got != "x" {
		t.Fatalf("not stored directly: %q, %v", got, err)
	}
	if got, err := v.Get(ref); err != nil || got != "x" {
		t.Fatalf("%q, %v", got, err)
	}
	if err := v.Delete(ref); err != nil {
		t.Fatal(err)
	}
}

// Another copy of the app, a development build say, shares the Keychain.
func TestVaultKeepsWhatAnotherCopyWrote(t *testing.T) {
	s := NewMemory()
	first, second := NewVault(s, "app"), NewVault(s, "app")
	set(t, first, "a", "1")
	set(t, second, "b", "2")
	set(t, first, "c", "3")
	fresh := NewVault(s, "app")
	want(t, fresh, "a", "1")
	want(t, fresh, "b", "2")
	want(t, fresh, "c", "3")
}
