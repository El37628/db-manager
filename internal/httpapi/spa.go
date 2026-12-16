package httpapi

import (
	"bytes"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"strings"

	"github.com/gin-gonic/gin"
)

// NewSPAHandler serves static SPA assets from embedded FS without falling back on API routes.
func NewSPAHandler(staticFS fs.FS, logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		reqPath := c.Request.URL.Path
		if reqPath == "/api" || strings.HasPrefix(reqPath, "/api/") {
			WriteError(c, http.StatusNotFound, ErrNotFound, "API endpoint not found")
			return
		}
		if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
			WriteMethodNotAllowed(c)
			return
		}
		if staticFS == nil {
			WriteError(c, http.StatusServiceUnavailable, ErrServiceUnavailable, "frontend assets are unavailable")
			return
		}

		clean := strings.TrimPrefix(path.Clean("/"+reqPath), "/")
		if clean == "" || clean == "." {
			clean = "index.html"
		}

		if fs.ValidPath(clean) {
			if info, err := fs.Stat(staticFS, clean); err == nil && !info.IsDir() {
				cacheControl := "no-cache"
				if strings.HasPrefix(clean, "assets/") {
					cacheControl = "public, max-age=31536000, immutable"
				}
				serveStaticFile(c, staticFS, clean, info, cacheControl, logger)
				return
			}
		}

		// Missing static asset paths (such as /assets/missing.js) must return 404 rather than HTML.
		if path.Ext(clean) != "" {
			WriteError(c, http.StatusNotFound, ErrNotFound, "static asset not found")
			return
		}

		indexInfo, err := fs.Stat(staticFS, "index.html")
		if err != nil || indexInfo.IsDir() {
			WriteError(c, http.StatusServiceUnavailable, ErrServiceUnavailable, "frontend index is not built")
			return
		}
		serveStaticFile(c, staticFS, "index.html", indexInfo, "no-cache", logger)
	}
}

func serveStaticFile(c *gin.Context, staticFS fs.FS, filePath string, info fs.FileInfo, cacheControl string, logger *slog.Logger) {
	f, err := staticFS.Open(filePath)
	if err != nil {
		logger.ErrorContext(c.Request.Context(), "open embedded asset failed", "path", filePath, "error", err)
		WriteError(c, http.StatusInternalServerError, ErrInternal, "failed to read static asset")
		return
	}
	defer f.Close()

	if ctype := mime.TypeByExtension(path.Ext(filePath)); ctype != "" {
		c.Writer.Header().Set("Content-Type", ctype)
	}
	if cacheControl != "" {
		c.Writer.Header().Set("Cache-Control", cacheControl)
	}

	if rs, ok := f.(io.ReadSeeker); ok {
		http.ServeContent(c.Writer, c.Request, info.Name(), info.ModTime(), rs)
		return
	}

	data, err := io.ReadAll(f)
	if err != nil {
		logger.ErrorContext(c.Request.Context(), "read embedded asset failed", "path", filePath, "error", err)
		WriteError(c, http.StatusInternalServerError, ErrInternal, "failed to read static asset")
		return
	}
	http.ServeContent(c.Writer, c.Request, info.Name(), info.ModTime(), bytes.NewReader(data))
}
