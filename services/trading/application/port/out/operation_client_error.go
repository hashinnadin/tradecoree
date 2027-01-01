package out

import "fmt"

// OperationClientError is the transport-neutral failure classification used by
// durable operation workers. Adapters translate remote transport errors into
// this type so application workers do not depend on gRPC status codes.
type OperationClientError struct {
	Code      string
	Retryable bool
	Cause     error
}

func (e *OperationClientError) Error() string {
	if e == nil {
		return "operation client error"
	}
	if e.Cause != nil {
		return fmt.Sprintf("operation client %s: %v", e.Code, e.Cause)
	}
	return fmt.Sprintf("operation client %s", e.Code)
}

func (e *OperationClientError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}
