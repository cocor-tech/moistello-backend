package redis

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWalletCacheKeyIsolationAndBoundedInvalidation(t *testing.T) {
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	ctx := context.Background()

	aliceKey := WalletCacheKey("wallet-alice", "balances", "summary")
	bobKey := WalletCacheKey("wallet-bob", "balances", "summary")
	aliceTxKey := WalletCacheKey("wallet-alice", "transactions", "list")

	require.NoError(t, client.Set(ctx, aliceKey, "alice-private", time.Minute).Err())
	require.NoError(t, client.Set(ctx, bobKey, "bob-private", time.Minute).Err())
	require.NoError(t, client.Set(ctx, aliceTxKey, "alice-tx", time.Minute).Err())

	aliceValue, err := client.Get(ctx, aliceKey).Result()
	require.NoError(t, err)
	assert.Equal(t, "alice-private", aliceValue)
	bobValue, err := client.Get(ctx, bobKey).Result()
	require.NoError(t, err)
	assert.NotEqual(t, aliceValue, bobValue)

	require.NoError(t, InvalidateWalletPrefix(ctx, client, WalletCachePrefix("wallet-alice", "balances")))

	assert.False(t, client.Exists(ctx, aliceKey).Val() == 1)
	assert.True(t, client.Exists(ctx, bobKey).Val() == 1)
	assert.True(t, client.Exists(ctx, aliceTxKey).Val() == 1)
}

func TestWalletCacheTTLExpiry(t *testing.T) {
	mr := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	ctx := context.Background()

	key := WalletCacheKey("wallet-alice", "balances", "summary")
	require.NoError(t, client.Set(ctx, key, "cached", 25*time.Millisecond).Err())

	assert.True(t, client.Exists(ctx, key).Val() == 1)
	mr.FastForward(30 * time.Millisecond)
	assert.False(t, client.Exists(ctx, key).Val() == 1)
}
