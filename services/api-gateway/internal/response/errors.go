package response

import (
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// WriteError sends a consistent API error response.
func WriteError(c *gin.Context, statusCode int, message string) {
	c.JSON(statusCode, gin.H{
		"error": message,
	})
}

// HandleGRPCError converts gRPC errors into HTTP errors.
func HandleGRPCError(c *gin.Context, operation string, err error) {
	log.Printf("%s failed: %v", operation, err)

	st, ok := status.FromError(err)
	if !ok {
		WriteError(c, http.StatusBadGateway, "service request failed")
		return
	}

	switch st.Code() {
	case codes.InvalidArgument:
		WriteError(c, http.StatusBadRequest, st.Message())

	case codes.Unauthenticated:
		WriteError(c, http.StatusUnauthorized, "authentication required")

	case codes.PermissionDenied:
		WriteError(c, http.StatusForbidden, "permission denied")

	case codes.NotFound:
		WriteError(c, http.StatusNotFound, st.Message())

	case codes.AlreadyExists:
		WriteError(c, http.StatusConflict, st.Message())

	case codes.FailedPrecondition:
		// Preserve the existing insufficient-balance behavior.
		WriteError(c, http.StatusPreconditionFailed, st.Message())

	case codes.ResourceExhausted:
		WriteError(c, http.StatusTooManyRequests, "too many requests")

	case codes.DeadlineExceeded:
		WriteError(c, http.StatusGatewayTimeout, "service request timed out")

	case codes.Unavailable:
		WriteError(c, http.StatusServiceUnavailable, "service temporarily unavailable")

	case codes.Canceled:
		if c.Request.Context().Err() != nil {
			return
		}
		WriteError(c, http.StatusBadGateway, "service request canceled")

	default:
		// Do not expose internal service details to the client.
		WriteError(c, http.StatusBadGateway, "service request failed")
	}
}
