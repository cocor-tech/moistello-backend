-- Issue #988: prevent concurrent or retried referrals from rewarding the same invitee twice.
--
-- Operator notes:
-- 1. uq_referrals_referred_id guarantees each invitee (referred_id) can complete at most one referral.
-- 2. uq_incentives_referral_invitee and uq_incentives_referral_reference guarantee at most one
--    referral reward incentive row per invitee (stored in metadata) and per referral_code (reference_id).

CREATE UNIQUE INDEX IF NOT EXISTS uq_referrals_referred_id
    ON referrals(referred_id)
    WHERE referred_id IS NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS uq_incentives_referral_invitee
    ON incentives(metadata)
    WHERE type = 'referral' AND metadata IS NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS uq_incentives_referral_reference
    ON incentives(reference_id)
    WHERE type = 'referral' AND reference_id IS NOT NULL;
