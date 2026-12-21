package totp

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRecoveryCodes_EachCodeWorksExactlyOnceAndRejectsAllReplayVariants(t *testing.T) {
	svc := NewService()
	codes, err := svc.GenerateBackupCodes()
	require.NoError(t, err)
	require.Len(t, codes, BackupCodeCount)

	stored := svc.HashBackupCodes(codes)
	redeemed := make([]string, 0, len(codes))

	for i, code := range codes {
		// Snapshot stored hashes before redemption to verify input slice immutability.
		before := append([]string(nil), stored...)

		remaining, ok := svc.ValidateBackupCode(code.Plain, stored)
		require.True(t, ok, "code %d (%s) should succeed on first use", i, code.Plain)
		assert.Equal(t, before, stored, "ValidateBackupCode must not mutate the caller's stored hash slice")
		assert.Len(t, remaining, BackupCodeCount-1-i)
		assert.NotContains(t, remaining, code.Hash)

		stored = remaining
		redeemed = append(redeemed, code.Plain)

		// Every previously redeemed code and all normalization variants must be rejected.
		for j, used := range redeemed {
			for _, variant := range recoveryReplayVariants(used) {
				next, replayed := svc.ValidateBackupCode(variant, stored)
				assert.False(t, replayed, "redeemed code %d variant %q must be rejected after step %d", j, variant, i)
				assert.Nil(t, next)
			}
		}
	}

	assert.Empty(t, stored, "all 10 recovery codes should be exhausted")
}

func TestRecoveryCodes_RegenerationRevokesAllPreviousCodes(t *testing.T) {
	svc := NewService()

	batchA, err := svc.GenerateBackupCodes()
	require.NoError(t, err)
	require.Len(t, batchA, BackupCodeCount)
	stored := svc.HashBackupCodes(batchA)

	// Consume three codes from batch A before rotating.
	for i := 0; i < 3; i++ {
		var ok bool
		stored, ok = svc.ValidateBackupCode(batchA[i].Plain, stored)
		require.True(t, ok)
	}
	require.Len(t, stored, BackupCodeCount-3)

	// Regenerate a brand-new set of 10 codes and replace stored hashes.
	batchB, err := svc.GenerateBackupCodes()
	require.NoError(t, err)
	require.Len(t, batchB, BackupCodeCount)
	stored = svc.HashBackupCodes(batchB)

	// Every single code from batch A (both previously used and previously unused)
	// must be rejected in every normalized form.
	for i, old := range batchA {
		for _, variant := range recoveryReplayVariants(old.Plain) {
			remaining, ok := svc.ValidateBackupCode(variant, stored)
			assert.False(t, ok, "old batch code %d variant %q must be invalidated after regeneration", i, variant)
			assert.Nil(t, remaining)
		}
	}

	// All 10 codes from batch B must work once and reject replay.
	for i, fresh := range batchB {
		remaining, ok := svc.ValidateBackupCode(fresh.Plain, stored)
		require.True(t, ok, "fresh batch code %d must succeed once", i)
		stored = remaining

		_, replayed := svc.ValidateBackupCode(fresh.Plain, stored)
		assert.False(t, replayed, "fresh batch code %d must reject immediate replay", i)
	}
	assert.Empty(t, stored)
}

func recoveryReplayVariants(code string) []string {
	noDash := strings.ReplaceAll(code, "-", "")
	spaces := strings.ReplaceAll(code, "-", " ")
	return []string{
		code,
		strings.ToLower(code),
		noDash,
		strings.ToLower(noDash),
		spaces,
		strings.ToLower(spaces),
		"  " + code + "\t",
	}
}
