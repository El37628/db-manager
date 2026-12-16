package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/db-manager/db-manager/internal/query"
	"github.com/gin-gonic/gin"
)

type ndjsonStreamWriter struct {
	w           http.ResponseWriter
	wroteHeader bool
}

func (n *ndjsonStreamWriter) Write(p []byte) (int, error) {
	if !n.wroteHeader {
		h := n.w.Header()
		h.Set("Content-Type", "application/x-ndjson; charset=utf-8")
		h.Set("Cache-Control", "no-store")
		h.Set("X-Accel-Buffering", "no")
		n.w.WriteHeader(http.StatusOK)
		n.wroteHeader = true
	}
	return n.w.Write(p)
}

func (n *ndjsonStreamWriter) Flush() {
	if fl, ok := n.w.(http.Flusher); ok {
		fl.Flush()
	}
}

func requestIDFromGin(c *gin.Context) string {
	v, _ := c.Get(ContextKeyRequestID)
	s, _ := v.(string)
	return s
}

func (d *phase2Deps) handleCreateQuery(c *gin.Context) {
	start := time.Now()
	user, _ := currentAuthUser(c)
	connID := c.Param("id")
	var req query.CreateRequest
	if !bindJSONBody(c, &req) {
		return
	}
	res, err := d.querySvc.Create(c.Request.Context(), user, connID, req)
	if err != nil {
		d.recordAudit(c, user.ID, connID, req.Schema, "sql.create", "rejected", start)
		writeQueryError(c, err)
		return
	}
	c.JSON(http.StatusCreated, res)
}

func (d *phase2Deps) handleStreamQuery(c *gin.Context) {
	user, _ := currentAuthUser(c)
	queryID := c.Param("id")

	rc := http.NewResponseController(c.Writer)
	_ = rc.SetWriteDeadline(time.Now().Add(150 * time.Second))

	sw := &ndjsonStreamWriter{w: c.Writer}
	if err := d.querySvc.Stream(c.Request.Context(), user, queryID, requestIDFromGin(c), sw, sw); err != nil {
		if !sw.wroteHeader {
			writeQueryError(c, err)
		}
		return
	}
}

func (d *phase2Deps) handleGetQueryStatus(c *gin.Context) {
	user, _ := currentAuthUser(c)
	queryID := c.Param("id")
	snap, err := d.querySvc.GetStatus(c.Request.Context(), user, queryID)
	if err != nil {
		writeQueryError(c, err)
		return
	}
	c.JSON(http.StatusOK, snap)
}

func (d *phase2Deps) handleCancelQuery(c *gin.Context) {
	user, _ := currentAuthUser(c)
	queryID := c.Param("id")
	res, err := d.querySvc.Cancel(c.Request.Context(), user, queryID, requestIDFromGin(c))
	if err != nil {
		writeQueryError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func (d *phase2Deps) handleExplainQuery(c *gin.Context) {
	user, _ := currentAuthUser(c)
	connID := c.Param("id")
	var req query.ExplainRequest
	if !bindJSONBody(c, &req) {
		return
	}
	res, err := d.querySvc.Explain(c.Request.Context(), user, connID, requestIDFromGin(c), req)
	if err != nil {
		writeQueryError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func writeQueryError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, query.ErrInvalidQuery):
		WriteError(c, http.StatusBadRequest, ErrBadRequest, err.Error())
	case errors.Is(err, query.ErrReadOnlyViolation), errors.Is(err, query.ErrQueryForbidden):
		WriteError(c, http.StatusForbidden, ErrPermissionDenied, err.Error())
	case errors.Is(err, query.ErrUnsupportedSQL), errors.Is(err, query.ErrExplainUnsupported):
		WriteError(c, http.StatusUnprocessableEntity, ErrUnsupportedFeature, err.Error())
	case errors.Is(err, query.ErrQueryNotFound):
		WriteError(c, http.StatusNotFound, ErrNotFound, err.Error())
	case errors.Is(err, query.ErrQueryAlreadyAttached):
		WriteError(c, http.StatusConflict, ErrConflict, err.Error())
	case errors.Is(err, query.ErrCapacityExceeded):
		WriteError(c, http.StatusTooManyRequests, ErrRateLimited, err.Error())
	default:
		writeDomainError(c, err)
	}
}
