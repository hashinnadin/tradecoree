// Package partition maps stock symbols to stable Matching Engine partitions.
package partition

import (
	"errors"
	"hash/fnv"
	"strings"
)

const DefaultPartitionCount = 16

var (
	ErrInvalidPartitionCount = errors.New("partition count must be positive")
	ErrInvalidSymbol         = errors.New("stock symbol is required")
)

// Mapper assigns normalized symbols to a fixed number of partitions.
type Mapper struct {
	partitionCount int
}

// NewMapper creates a mapper using the supplied partition count.
func NewMapper(partitionCount int) (*Mapper, error) {
	if partitionCount <= 0 {
		return nil, ErrInvalidPartitionCount
	}
	return &Mapper{partitionCount: partitionCount}, nil
}

// NewDefaultMapper creates a mapper with the initial default partition count.
func NewDefaultMapper() *Mapper {
	return &Mapper{partitionCount: DefaultPartitionCount}
}

// PartitionID returns the stable partition for symbol. Symbols are trimmed
// and uppercased before FNV-1a hashing.
func (m *Mapper) PartitionID(symbol string) (int, error) {
	if m == nil || m.partitionCount <= 0 {
		return 0, ErrInvalidPartitionCount
	}
	normalized := strings.ToUpper(strings.TrimSpace(symbol))
	if normalized == "" {
		return 0, ErrInvalidSymbol
	}

	hasher := fnv.New64a()
	_, _ = hasher.Write([]byte(normalized))
	return int(hasher.Sum64() % uint64(m.partitionCount)), nil
}

// PartitionCount returns the number of partitions configured for the mapper.
func (m *Mapper) PartitionCount() int {
	if m == nil {
		return 0
	}
	return m.partitionCount
}
