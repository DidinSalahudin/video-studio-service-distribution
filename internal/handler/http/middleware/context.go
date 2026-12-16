package middleware

import (
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

const (
	CtxKeyUserID      = "user_id"
	CtxKeyWorkspaceID = "workspace_id"
	CtxKeyRole        = "role"
	CtxKeyUserEmail   = "user_email"
	CtxKeyTraceID     = "trace_id"
)

func UserID(c *fiber.Ctx) uuid.UUID {
	val, ok := c.Locals(CtxKeyUserID).(uuid.UUID)
	if !ok {
		return uuid.Nil
	}
	return val
}

func WorkspaceID(c *fiber.Ctx) uuid.UUID {
	val, ok := c.Locals(CtxKeyWorkspaceID).(uuid.UUID)
	if !ok {
		return uuid.Nil
	}
	return val
}

func Role(c *fiber.Ctx) string {
	val, ok := c.Locals(CtxKeyRole).(string)
	if !ok {
		return ""
	}
	return val
}

func UserEmail(c *fiber.Ctx) string {
	val, ok := c.Locals(CtxKeyUserEmail).(string)
	if !ok {
		return ""
	}
	return val
}

func TraceID(c *fiber.Ctx) string {
	if val, ok := c.Locals(CtxKeyTraceID).(string); ok && strings.TrimSpace(val) != "" {
		return val
	}
	return strings.TrimSpace(c.Get("X-Trace-ID"))
}
