package response

import "github.com/gofiber/fiber/v2"

type APIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type ErrorResponse struct {
	Error APIError `json:"error"`
}

func JSONError(c *fiber.Ctx, status int, code, message string) error {
	return c.Status(status).JSON(ErrorResponse{
		Error: APIError{
			Code:    code,
			Message: message,
		},
	})
}

func JSONSuccess(c *fiber.Ctx, status int, data any) error {
	if data == nil {
		return c.SendStatus(status)
	}
	return c.Status(status).JSON(data)
}
