package secrets

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

// VaultAccount is the account of the one item a Vault keeps its secrets in. A reference
// from a config file can name it, so it is refused: it would hand out every secret.
const VaultAccount = "vault"

// Vault keeps a service's secrets together in one item of the underlying store. macOS
// asks for permission per item and per build of an ad-hoc signed app, so one item means
// one prompt after a rebuild instead of one for each secret. Secrets of other services
// go straight through.
//
// A vault that cannot be read is never overwritten: a denied prompt or a damaged item is
// an error, not an empty vault.
type Vault struct {
	base    Store
	service string

	mu sync.Mutex
	// values is what the vault holds; nil until it is read.
	values map[string][]byte
}

// NewVault returns a Vault over base for service.
func NewVault(base Store, service string) *Vault {
	return &Vault{base: base, service: service}
}

var _ Store = (*Vault)(nil)

type vaultFile struct {
	Version int               `json:"version"`
	Secrets map[string][]byte `json:"secrets"`
}

func (v *Vault) ref() Ref { return Ref{Service: v.service, Account: VaultAccount} }

// read returns what is in the vault item: nothing when there is no such item.
func (v *Vault) read() (map[string][]byte, error) {
	raw, err := v.base.Get(v.ref())
	if errors.Is(err, ErrNotFound) {
		return map[string][]byte{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("secrets: read the vault: %w", err)
	}
	var f vaultFile
	if err := json.Unmarshal([]byte(raw), &f); err != nil {
		return nil, fmt.Errorf("secrets: the vault %s cannot be read, and is left as it is: %w", v.ref(), err)
	}
	if f.Secrets == nil {
		f.Secrets = map[string][]byte{}
	}
	return f.Secrets, nil
}

func (v *Vault) write(values map[string][]byte) error {
	raw, err := json.Marshal(vaultFile{Version: 1, Secrets: values})
	if err != nil {
		return err
	}
	return v.base.Set(v.ref(), string(raw))
}

func (v *Vault) Get(ref Ref) (string, error) {
	if ref.Service != v.service {
		return v.base.Get(ref)
	}
	if ref.Account == VaultAccount {
		return "", ErrNotFound
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.values == nil {
		values, err := v.read()
		if err != nil {
			return "", err
		}
		v.values = values
	}
	value, ok := v.values[ref.Account]
	if !ok {
		return "", ErrNotFound
	}
	return string(value), nil
}

// change applies an edit to what the store holds now, since another copy of the app may
// have written since this one read.
func (v *Vault) change(edit func(map[string][]byte) error) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	values, err := v.read()
	if err != nil {
		return err
	}
	if err := edit(values); err != nil {
		return err
	}
	if err := v.write(values); err != nil {
		return err
	}
	v.values = values
	return nil
}

func (v *Vault) Set(ref Ref, value string) error {
	if ref.Service != v.service {
		return v.base.Set(ref, value)
	}
	if ref.Account == VaultAccount {
		return fmt.Errorf("secrets: %s is the vault itself", ref)
	}
	return v.change(func(values map[string][]byte) error {
		values[ref.Account] = []byte(value)
		return nil
	})
}

func (v *Vault) Delete(ref Ref) error {
	if ref.Service != v.service {
		return v.base.Delete(ref)
	}
	if ref.Account == VaultAccount {
		return fmt.Errorf("secrets: %s is the vault itself", ref)
	}
	return v.change(func(values map[string][]byte) error {
		if _, ok := values[ref.Account]; !ok {
			return ErrNotFound
		}
		delete(values, ref.Account)
		return nil
	})
}
