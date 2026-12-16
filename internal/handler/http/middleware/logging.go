package middleware

import (
	"fmt"
	"strings"
	"time"

	"github.com/DidinSalahudin/service-distribution/internal/pkg/activitylog"
	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

// NewActivityLoggingMiddleware ensures X-Trace-ID propagation and asynchronously
// ships HTTP mutations & error responses (>=400) to service-cms-core.
func NewActivityLoggingMiddleware(shipper *activitylog.Shipper) fiber.Handler {
	return func(c *fiber.Ctx) error {
		traceID := strings.TrimSpace(c.Get("X-Trace-ID"))
		if traceID == "" {
			traceID = uuid.NewString()
		}
		c.Locals(CtxKeyTraceID, traceID)
		c.Set("X-Trace-ID", traceID)

		start := time.Now()
		err := c.Next()
		latency := time.Since(start)

		if shipper == nil {
			return err
		}

		statusCode := c.Response().StatusCode()
		if err != nil {
			if fe, ok := err.(*fiber.Error); ok {
				statusCode = fe.Code
			} else if statusCode < 400 {
				statusCode = fiber.StatusInternalServerError
			}
		}

		method := strings.ToUpper(c.Method())
		if !shouldShipRequest(method, statusCode, err) {
			return err
		}

		level := "INFO"
		status := "SUCCESS"
		if statusCode >= 500 {
			level = "ERROR"
			status = "FAILED"
		} else if statusCode >= 400 || err != nil {
			level = "WARN"
			status = "FAILED"
		}

		var wsPtr *uuid.UUID
		if ws := WorkspaceID(c); ws != uuid.Nil {
			wsCopy := ws
			wsPtr = &wsCopy
		}
		var userPtr *uuid.UUID
		if uid := UserID(c); uid != uuid.Nil {
			uidCopy := uid
			userPtr = &uidCopy
		}

		var errCode, errDetail string
		if err != nil {
			errDetail = err.Error()
		}
		if statusCode >= 400 {
			errCode = fmt.Sprintf("HTTP_%d", statusCode)
		}

		durMs := int(latency.Milliseconds())
		sc := statusCode
		shipper.Emit(activitylog.ActivityEvent{
			TraceID:        traceID,
			WorkspaceID:    wsPtr,
			UserID:         userPtr,
			ServiceName:    "service-distribution",
			Feature:        "distribution_api",
			Action:         fmt.Sprintf("%s %s", method, c.Path()),
			Level:          level,
			Status:         status,
			HTTPMethod:     method,
			HTTPPath:       c.Path(),
			HTTPStatusCode: &sc,
			DurationMs:     &durMs,
			Message:        fmt.Sprintf("%s %s -> %d (%dms)", method, c.Path(), statusCode, durMs),
			ErrorCode:      errCode,
			ErrorDetail:    errDetail,
		})

		return err
	}
}

func shouldShipRequest(method string, statusCode int, err error) bool {
	if err != nil || statusCode >= 400 {
		return true
	}
	switch method {
	case fiber.MethodPost, fiber.MethodPut, fiber.MethodPatch, fiber.MethodDelete:
		return true
	default:
		return false
	}
}
