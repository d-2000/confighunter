-- Isolated benchmark runs have their own explicit profile. The queue producer
-- remains disabled by default until the runner sandbox is proven safe.
ALTER TABLE test_runs DROP CONSTRAINT IF EXISTS test_runs_profile_check;
ALTER TABLE test_runs ADD CONSTRAINT test_runs_profile_check
    CHECK (profile IN ('quick', 'standard', 'deep', 'isolated')) NOT VALID;
ALTER TABLE test_runs VALIDATE CONSTRAINT test_runs_profile_check;
