package partition

import (
	"errors"
	"testing"
)

func TestPartitionIDIsStableForSameSymbol(t *testing.T) {
	mapper, err := NewMapper(16)
	if err != nil {
		t.Fatal(err)
	}
	want, err := mapper.PartitionID("INFY")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		got, err := mapper.PartitionID("INFY")
		if err != nil || got != want {
			t.Fatalf("PartitionID() = %d, %v; want %d, nil", got, err, want)
		}
	}
}

func TestPartitionIDNormalizesCaseAndWhitespace(t *testing.T) {
	mapper := NewDefaultMapper()
	want, err := mapper.PartitionID("INFY")
	if err != nil {
		t.Fatal(err)
	}
	for _, symbol := range []string{" infy", "INFY ", "  InFy  "} {
		got, err := mapper.PartitionID(symbol)
		if err != nil || got != want {
			t.Errorf("PartitionID(%q) = %d, %v; want %d, nil", symbol, got, err, want)
		}
	}
}

func TestPartitionIDsAreInRange(t *testing.T) {
	const count = 7
	mapper, err := NewMapper(count)
	if err != nil {
		t.Fatal(err)
	}
	for _, symbol := range []string{"INFY", "TCS", "RELIANCE", "HDFCBANK", "NIFTY50"} {
		got, err := mapper.PartitionID(symbol)
		if err != nil {
			t.Fatal(err)
		}
		if got < 0 || got >= count {
			t.Errorf("PartitionID(%q) = %d, outside [0, %d)", symbol, got, count)
		}
	}
}

func TestPartitionIDIsDeterministicAcrossMappers(t *testing.T) {
	first, err := NewMapper(16)
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewMapper(16)
	if err != nil {
		t.Fatal(err)
	}
	for _, symbol := range []string{"INFY", "TCS", "RELIANCE"} {
		got, err := first.PartitionID(symbol)
		if err != nil {
			t.Fatal(err)
		}
		other, err := second.PartitionID(symbol)
		if err != nil || other != got {
			t.Errorf("separate mapper gave %d, %v for %q; want %d", other, err, symbol, got)
		}
	}
}

func TestNewMapperRejectsInvalidPartitionCount(t *testing.T) {
	for _, count := range []int{0, -1} {
		if mapper, err := NewMapper(count); mapper != nil || !errors.Is(err, ErrInvalidPartitionCount) {
			t.Errorf("NewMapper(%d) = %v, %v; want nil, ErrInvalidPartitionCount", count, mapper, err)
		}
	}
}

func TestPartitionIDRejectsEmptySymbol(t *testing.T) {
	mapper := NewDefaultMapper()
	for _, symbol := range []string{"", " \t\n "} {
		if id, err := mapper.PartitionID(symbol); id != 0 || !errors.Is(err, ErrInvalidSymbol) {
			t.Errorf("PartitionID(%q) = %d, %v; want 0, ErrInvalidSymbol", symbol, id, err)
		}
	}
}

func TestDefaultMapperUsesSixteenPartitions(t *testing.T) {
	if DefaultPartitionCount != 16 {
		t.Fatalf("DefaultPartitionCount = %d, want 16", DefaultPartitionCount)
	}
	if got := NewDefaultMapper().PartitionCount(); got != DefaultPartitionCount {
		t.Fatalf("default partition count = %d, want 16", got)
	}
}
