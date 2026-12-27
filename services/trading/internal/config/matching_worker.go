package config

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/hashinnadin/TradeCore/services/trading/internal/matching/partition"
)

const (
	defaultMatchingWorkerMaxPartitions   = partition.DefaultPartitionCount
	defaultMatchingWorkerOwnershipLease  = 30 * time.Second
	defaultMatchingWorkerRenewalInterval = 10 * time.Second
	defaultMatchingWorkerCommandLease    = 30 * time.Second
	defaultMatchingWorkerPollInterval    = 500 * time.Millisecond
	defaultMatchingWorkerShutdownTimeout = 10 * time.Second
)

// MatchingWorkerConfig contains runtime settings for the Trading Service's
// future in-process matching worker. OwnerID is intentionally runtime-scoped.
type MatchingWorkerConfig struct {
	MaxPartitions   int
	OwnershipLease  time.Duration
	RenewalInterval time.Duration
	CommandLease    time.Duration
	PollInterval    time.Duration
	ShutdownTimeout time.Duration
}

// LoadMatchingWorkerConfig loads matching worker settings from environment
// variables, applying the documented defaults when an override is absent.
func LoadMatchingWorkerConfig() (MatchingWorkerConfig, error) {
	cfg := MatchingWorkerConfig{
		MaxPartitions:   defaultMatchingWorkerMaxPartitions,
		OwnershipLease:  defaultMatchingWorkerOwnershipLease,
		RenewalInterval: defaultMatchingWorkerRenewalInterval,
		CommandLease:    defaultMatchingWorkerCommandLease,
		PollInterval:    defaultMatchingWorkerPollInterval,
		ShutdownTimeout: defaultMatchingWorkerShutdownTimeout,
	}

	if value := os.Getenv("TRADING_MATCHING_WORKER_MAX_PARTITIONS"); value != "" {
		maxPartitions, err := strconv.Atoi(value)
		if err != nil {
			return MatchingWorkerConfig{}, fmt.Errorf("TRADING_MATCHING_WORKER_MAX_PARTITIONS must be an integer between 1 and %d", partition.DefaultPartitionCount)
		}
		cfg.MaxPartitions = maxPartitions
	}

	for _, setting := range []struct {
		name   string
		unit   time.Duration
		target *time.Duration
	}{
		{"TRADING_MATCHING_WORKER_OWNERSHIP_LEASE_SECONDS", time.Second, &cfg.OwnershipLease},
		{"TRADING_MATCHING_WORKER_RENEWAL_INTERVAL_SECONDS", time.Second, &cfg.RenewalInterval},
		{"TRADING_MATCHING_WORKER_COMMAND_LEASE_SECONDS", time.Second, &cfg.CommandLease},
		{"TRADING_MATCHING_WORKER_POLL_INTERVAL_MILLISECONDS", time.Millisecond, &cfg.PollInterval},
		{"TRADING_MATCHING_WORKER_SHUTDOWN_TIMEOUT_SECONDS", time.Second, &cfg.ShutdownTimeout},
	} {
		value := os.Getenv(setting.name)
		if value == "" {
			continue
		}
		duration, err := parsePositiveDurationInteger(setting.name, value, setting.unit)
		if err != nil {
			return MatchingWorkerConfig{}, err
		}
		*setting.target = duration
	}

	if err := cfg.Validate(); err != nil {
		return MatchingWorkerConfig{}, err
	}
	return cfg, nil
}

// Validate checks worker limits and timing relationships before runtime use.
func (cfg MatchingWorkerConfig) Validate() error {
	if cfg.MaxPartitions < 1 || cfg.MaxPartitions > partition.DefaultPartitionCount {
		return fmt.Errorf("matching worker max partitions must be between 1 and %d", partition.DefaultPartitionCount)
	}
	if cfg.OwnershipLease <= 0 {
		return fmt.Errorf("matching worker ownership lease must be positive")
	}
	if cfg.RenewalInterval <= 0 {
		return fmt.Errorf("matching worker renewal interval must be positive")
	}
	if cfg.CommandLease <= 0 {
		return fmt.Errorf("matching worker command lease must be positive")
	}
	if cfg.PollInterval <= 0 {
		return fmt.Errorf("matching worker poll interval must be positive")
	}
	if cfg.ShutdownTimeout <= 0 {
		return fmt.Errorf("matching worker shutdown timeout must be positive")
	}
	if cfg.RenewalInterval >= cfg.OwnershipLease {
		return fmt.Errorf("matching worker renewal interval must be shorter than ownership lease")
	}
	return nil
}

func parsePositiveDurationInteger(name, value string, unit time.Duration) (time.Duration, error) {
	amount, err := strconv.ParseInt(value, 10, 64)
	if err != nil || amount <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer", name)
	}
	const maxInt64 = int64(^uint64(0) >> 1)
	if int64(unit) <= 0 || amount > maxInt64/int64(unit) {
		return 0, fmt.Errorf("%s is too large", name)
	}
	return time.Duration(amount) * unit, nil
}
