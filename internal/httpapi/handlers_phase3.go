package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/db-manager/db-manager/internal/browse"
	"github.com/gin-gonic/gin"
)

func (d *phase2Deps) handleBrowsePage(c *gin.Context) {
	start := time.Now()
	user, _ := currentAuthUser(c)
	connID := c.Param("id")
	var req browse.PageRequest
	if !bindJSONBody(c, &req) {
		return
	}
	res, err := d.browseSvc.BrowsePage(c.Request.Context(), user, connID, req)
	if err != nil {
		d.recordAudit(c, user.ID, connID, req.Schema, "browse.page", "failed", start)
		writeBrowseError(c, err)
		return
	}
	d.recordAudit(c, user.ID, connID, req.Schema, "browse.page", "ok", start)
	c.JSON(http.StatusOK, res)
}

func (d *phase2Deps) handleBrowseCell(c *gin.Context) {
	start := time.Now()
	user, _ := currentAuthUser(c)
	connID := c.Param("id")
	var req browse.CellRequest
	if !bindJSONBody(c, &req) {
		return
	}
	res, err := d.browseSvc.FetchCell(c.Request.Context(), user, connID, req)
	if err != nil {
		d.recordAudit(c, user.ID, connID, req.Schema, "browse.cell", "failed", start)
		writeBrowseError(c, err)
		return
	}
	d.recordAudit(c, user.ID, connID, req.Schema, "browse.cell", "ok", start)
	c.JSON(http.StatusOK, res)
}

func (d *phase2Deps) handleBrowseCount(c *gin.Context) {
	start := time.Now()
	user, _ := currentAuthUser(c)
	connID := c.Param("id")
	var req browse.CountRequest
	if !bindJSONBody(c, &req) {
		return
	}
	res, err := d.browseSvc.CountRows(c.Request.Context(), user, connID, req)
	if err != nil {
		d.recordAudit(c, user.ID, connID, req.Schema, "browse.count", "failed", start)
		writeBrowseError(c, err)
		return
	}
	d.recordAudit(c, user.ID, connID, req.Schema, "browse.count", "ok", start)
	c.JSON(http.StatusOK, res)
}

func writeBrowseError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, browse.ErrInvalidBrowseRequest), errors.Is(err, browse.ErrInvalidCursor):
		WriteError(c, http.StatusBadRequest, ErrBadRequest, err.Error())
	case errors.Is(err, browse.ErrCellLookupUnsupported):
		WriteError(c, http.StatusUnprocessableEntity, ErrUnsupportedFeature, err.Error())
	default:
		writeDomainError(c, err)
	}
}
