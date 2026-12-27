package config

import (
	"testing"
	"time"
)

func clearMatchingWorkerEnv(t *testing.T) {
	t.Helper()
	for _, name := range []string{
		"TRADING_MATCHING_WORKER_MAX_PARTITIONS",
		"TRADING_MATCHING_WORKER_OWNERSHIP_LEASE_SECONDS",
		"TRADING_MATCHING_WORKER_RENEWAL_INTERVAL_SECONDS",
		"TRADING_MATCHING_WORKER_COMMAND_LEASE_SECONDS",
		"TRADING_MATCHING_WORKER_POLL_INTERVAL_MILLISECONDS",
		"TRADING_MATCHING_WORKER_SHUTDOWN_TIMEOUT_SECONDS",
	} {
		t.Setenv(name, "")
	}
}

func TestLoadMatchingWorkerConfigDefaults(t *testing.T) {
	clearMatchingWorkerEnv(t)
	cfg, err := LoadMatchingWorkerConfig()
	if err != nil {
		t.Fatalf("LoadMatchingWorkerConfig() error = %v", err)
	}
	want := MatchingWorkerConfig{
		MaxPartitions:   16,
		OwnershipLease:  30 * time.Second,
		RenewalInterval: 10 * time.Second,
		CommandLease:    30 * time.Second,
		PollInterval:    500 * time.Millisecond,
		ShutdownTimeout: 10 * time.Second,
	}
	if cfg != want {
		t.Fatalf("config = %+v, want %+v", cfg, want)
	}
}

func TestLoadMatchingWorkerConfigEnvironmentOverrides(t *testing.T) {
	clearMatchingWorkerEnv(t)
	t.Setenv("TRADING_MATCHING_WORKER_MAX_PARTITIONS", "8")
	t.Setenv("TRADING_MATCHING_WORKER_OWNERSHIP_LEASE_SECONDS", "45")
	t.Setenv("TRADING_MATCHING_WORKER_RENEWAL_INTERVAL_SECONDS", "12")
	t.Setenv("TRADING_MATCHING_WORKER_COMMAND_LEASE_SECONDS", "20")
	t.Setenv("TRADING_MATCHING_WORKER_POLL_INTERVAL_MILLISECONDS", "250")
	t.Setenv("TRADING_MATCHING_WORKER_SHUTDOWN_TIMEOUT_SECONDS", "6")

	cfg, err := LoadMatchingWorkerConfig()
	if err != nil {
		t.Fatalf("LoadMatchingWorkerConfig() error = %v", err)
	}
	if cfg.MaxPartitions != 8 || cfg.OwnershipLease != 45*time.Second ||
		cfg.RenewalInterval != 12*time.Second || cfg.CommandLease != 20*time.Second ||
		cfg.PollInterval != 250*time.Millisecond || cfg.ShutdownTimeout != 6*time.Second {
		t.Fatalf("loaded config = %+v", cfg)
	}
}

func TestMatchingWorkerConfigRejectsInvalidValues(t *testing.T) {
	tests := []struct {
		name string
		cfg  MatchingWorkerConfig
	}{
		{"zero partitions", MatchingWorkerConfig{MaxPartitions: 0, OwnershipLease: time.Second, RenewalInterval: time.Millisecond, CommandLease: time.Second, PollInterval: time.Millisecond, ShutdownTimeout: time.Second}},
		{"too many partitions", MatchingWorkerConfig{MaxPartitions: 17, OwnershipLease: time.Second, RenewalInterval: time.Millisecond, CommandLease: time.Second, PollInterval: time.Millisecond, ShutdownTimeout: time.Second}},
		{"zero ownership lease", MatchingWorkerConfig{MaxPartitions: 1, OwnershipLease: 0, RenewalInterval: time.Millisecond, CommandLease: time.Second, PollInterval: time.Millisecond, ShutdownTimeout: time.Second}},
		{"zero renewal interval", MatchingWorkerConfig{MaxPartitions: 1, OwnershipLease: time.Second, RenewalInterval: 0, CommandLease: time.Second, PollInterval: time.Millisecond, ShutdownTimeout: time.Second}},
		{"zero command lease", MatchingWorkerConfig{MaxPartitions: 1, OwnershipLease: time.Second, RenewalInterval: time.Millisecond, CommandLease: 0, PollInterval: time.Millisecond, ShutdownTimeout: time.Second}},
		{"zero poll interval", MatchingWorkerConfig{MaxPartitions: 1, OwnershipLease: time.Second, RenewalInterval: time.Millisecond, CommandLease: time.Second, PollInterval: 0, ShutdownTimeout: time.Second}},
		{"zero shutdown timeout", MatchingWorkerConfig{MaxPartitions: 1, OwnershipLease: time.Second, RenewalInterval: time.Millisecond, CommandLease: time.Second, PollInterval: time.Millisecond, ShutdownTimeout: 0}},
		{"renewal equals lease", MatchingWorkerConfig{MaxPartitions: 1, OwnershipLease: time.Second, RenewalInterval: time.Second, CommandLease: time.Second, PollInterval: time.Millisecond, ShutdownTimeout: time.Second}},
		{"renewal exceeds lease", MatchingWorkerConfig{MaxPartitions: 1, OwnershipLease: time.Second, RenewalInterval: 2 * time.Second, CommandLease: time.Second, PollInterval: time.Millisecond, ShutdownTimeout: time.Second}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := test.cfg.Validate(); err == nil {
				t.Fatal("expected invalid configuration to be rejected")
			}
		})
	}
}

func TestLoadMatchingWorkerConfigRejectsMalformedAndOverflowDurations(t *testing.T) {
	tests := []struct {
		name  string
		value string
	}{
		{"malformed", "not-a-number"},
		{"zero", "0"},
		{"negative", "-1"},
		{"overflow", "9223372036854775807"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			clearMatchingWorkerEnv(t)
			t.Setenv("TRADING_MATCHING_WORKER_OWNERSHIP_LEASE_SECONDS", test.value)
			if _, err := LoadMatchingWorkerConfig(); err == nil {
				t.Fatal("expected invalid duration to be rejected")
			}
		})
	}
}
