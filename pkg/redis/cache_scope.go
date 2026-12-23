package redis

import (
	"context"
	"strings"

	"github.com/redis/go-redis/v9"
)

// WalletCachePrefix scopes Redis cache entries to a single wallet and endpoint
// so one wallet's private data is never returned for another wallet.
func WalletCachePrefix(wallet, endpoint string) string {
	return "cache:" + wallet + ":" + endpoint + ":"
}

// WalletCacheKey builds a wallet-scoped cache key for an endpoint and suffix.
func WalletCacheKey(wallet, endpoint, suffix string) string {
	return WalletCachePrefix(wallet, endpoint) + suffix
}

// InvalidateWalletPrefix deletes only keys that begin with prefix. It scans
// with SCAN rather than KEYS so it stays safe on a shared Redis instance.
func InvalidateWalletPrefix(ctx context.Context, client *redis.Client, prefix string) error {
	var cursor uint64
	for {
		keys, next, err := client.Scan(ctx, cursor, prefix+"*", 100).Result()
		if err != nil {
			return err
		}
		for _, key := range keys {
			if !strings.HasPrefix(key, prefix) {
				continue
			}
			if err := client.Del(ctx, key).Err(); err != nil {
				return err
			}
		}
		cursor = next
		if cursor == 0 {
			return nil
		}
	}
}
