package serverprofile

// KeyedVault 给凭据库键统一追加后缀的适配器：Mock Profile 用它隔离凭据，
// 使 Mock 登录永不覆盖真实飞书凭据（迭代 021）。

import (
	"context"

	"github.com/billgone/feicraft/internal/auth"
)

type KeyedVault struct {
	// Inner 是底层凭据库（生产 OS 凭据库或测试注入实现）。
	Inner auth.Vault
	// Suffix 是追加到每个键尾的后缀（Profile.VaultKeySuffix()）。
	Suffix string
}

func (v KeyedVault) Get(ctx context.Context, key string) ([]byte, error) {
	return v.Inner.Get(ctx, key+v.Suffix)
}

func (v KeyedVault) Set(ctx context.Context, key string, value []byte) error {
	return v.Inner.Set(ctx, key+v.Suffix, value)
}

func (v KeyedVault) Delete(ctx context.Context, key string) error {
	return v.Inner.Delete(ctx, key+v.Suffix)
}
