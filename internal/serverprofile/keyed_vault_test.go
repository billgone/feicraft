package serverprofile

// KeyedVault 测试：凭据键追加 Profile 后缀，实现 Mock/真实凭据隔离。

import (
	"context"
	"errors"
	"testing"

	"github.com/billgone/feicraft/internal/auth"
)

type recordingVault struct {
	getKeys    []string
	setKeys    []string
	deleteKeys []string
	value      []byte
}

func (v *recordingVault) Get(_ context.Context, key string) ([]byte, error) {
	v.getKeys = append(v.getKeys, key)
	if v.value == nil {
		return nil, auth.ErrNoCredentials
	}
	return append([]byte(nil), v.value...), nil
}

func (v *recordingVault) Set(_ context.Context, key string, value []byte) error {
	v.setKeys = append(v.setKeys, key)
	v.value = append([]byte(nil), value...)
	return nil
}

func (v *recordingVault) Delete(_ context.Context, key string) error {
	v.deleteKeys = append(v.deleteKeys, key)
	v.value = nil
	return nil
}

func TestKeyedVaultSuffixesEveryKey(t *testing.T) {
	inner := &recordingVault{}
	vault := KeyedVault{Inner: inner, Suffix: ".mock"}
	ctx := context.Background()
	if _, err := vault.Get(ctx, auth.CredentialKey); err != nil && !errors.Is(err, auth.ErrNoCredentials) {
		t.Fatal(err)
	}
	if err := vault.Set(ctx, auth.CredentialKey, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := vault.Delete(ctx, auth.CredentialKey); err != nil {
		t.Fatal(err)
	}
	for _, got := range [][]string{inner.getKeys, inner.setKeys, inner.deleteKeys} {
		if len(got) != 1 || got[0] != auth.CredentialKey+".mock" {
			t.Fatalf("键未追加后缀: %v", got)
		}
	}
}

var _ auth.Vault = KeyedVault{}
