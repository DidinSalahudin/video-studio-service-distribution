package http

import (
	"os"

	"github.com/DidinSalahudin/service-distribution/internal/config"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/basicauth"
)

type DocsHandler struct {
	specPath string
}

func NewDocsHandler(specPath string) *DocsHandler {
	return &DocsHandler{specPath: specPath}
}

func (h *DocsHandler) Mount(app *fiber.App, cfg config.Config) {
	docsGroup := app.Group("/docs")

	if cfg.Docs.Username != "" && cfg.Docs.Password != "" && cfg.API.Env == "production" {
		docsGroup.Use(basicauth.New(basicauth.Config{
			Users: map[string]string{
				cfg.Docs.Username: cfg.Docs.Password,
			},
		}))
	}

	docsGroup.Get("/spec", h.ServeSpec)
	docsGroup.Get("/", h.ServeUI)
}

func (h *DocsHandler) ServeSpec(c *fiber.Ctx) error {
	data, err := os.ReadFile(h.specPath)
	if err != nil {
		// Fallback to relative path
		data, err = os.ReadFile("docs/api-spec.yaml")
		if err != nil {
			return c.Status(fiber.StatusNotFound).SendString("api-spec.yaml not found")
		}
	}
	c.Set("Content-Type", "application/yaml")
	return c.Send(data)
}

func (h *DocsHandler) ServeUI(c *fiber.Ctx) error {
	html := `<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>Video Studio - Distribution API Docs</title>
  <link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@5.11.0/swagger-ui.css" />
</head>
<body>
<div id="swagger-ui"></div>
<script src="https://unpkg.com/swagger-ui-dist@5.11.0/swagger-ui-bundle.js" crossorigin></script>
<script>
  window.onload = () => {
    window.ui = SwaggerUIBundle({
      url: '/docs/spec',
      dom_id: '#swagger-ui',
    });
  };
</script>
</body>
</html>`
	c.Set("Content-Type", "text/html; charset=utf-8")
	return c.SendString(html)
}
