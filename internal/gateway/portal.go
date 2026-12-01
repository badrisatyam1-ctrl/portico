package gateway

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed static
var static embed.FS

func portalHandler() http.Handler {
	sub, _ := fs.Sub(static, "static")
	return http.FileServer(http.FS(sub))
}
