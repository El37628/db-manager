package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/mutate"
	"github.com/gin-gonic/gin"
)

func (d *phase2Deps) handlePreviewRowMutation(c *gin.Context) {
	user, _ := currentAuthUser(c)
	var req mutate.RowMutationPreviewRequest
	if !bindJSONBody(c, &req) {
		return
	}
	res, err := d.mutateSvc.PreviewRowMutation(c.Request.Context(), user, c.Param("id"), req)
	if err != nil {
		writeMutateError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func (d *phase2Deps) handleInsertRow(c *gin.Context) {
	user, _ := currentAuthUser(c)
	var req mutate.RowInsertRequest
	if !bindJSONBody(c, &req) {
		return
	}
	res, err := d.mutateSvc.InsertRow(c.Request.Context(), user, c.Param("id"), requestIDFromGin(c), req)
	if err != nil {
		writeMutateError(c, err)
		return
	}
	c.JSON(http.StatusCreated, res)
}

func (d *phase2Deps) handleUpdateRow(c *gin.Context) {
	user, _ := currentAuthUser(c)
	var req mutate.RowUpdateRequest
	if !bindJSONBody(c, &req) {
		return
	}
	res, err := d.mutateSvc.UpdateRow(c.Request.Context(), user, c.Param("id"), requestIDFromGin(c), req)
	if err != nil {
		writeMutateError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func (d *phase2Deps) handleDeleteRow(c *gin.Context) {
	user, _ := currentAuthUser(c)
	var req mutate.RowDeleteRequest
	if !bindJSONBody(c, &req) {
		return
	}
	res, err := d.mutateSvc.DeleteRow(c.Request.Context(), user, c.Param("id"), requestIDFromGin(c), req)
	if err != nil {
		writeMutateError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func (d *phase2Deps) handlePreviewSchemaOp(c *gin.Context) {
	user, _ := currentAuthUser(c)
	var req mutate.SchemaOpRequest
	if !bindJSONBody(c, &req) {
		return
	}
	res, err := d.mutateSvc.PreviewSchemaOp(c.Request.Context(), user, c.Param("id"), req)
	if err != nil {
		writeMutateError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func (d *phase2Deps) handleApplySchemaOp(c *gin.Context) {
	user, _ := currentAuthUser(c)
	var req mutate.SchemaApplyRequest
	if !bindJSONBody(c, &req) {
		return
	}
	res, err := d.mutateSvc.ApplySchemaOp(c.Request.Context(), user, c.Param("id"), requestIDFromGin(c), req)
	if err != nil {
		writeMutateError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func (d *phase2Deps) handlePreviewWriteSQL(c *gin.Context) {
	user, _ := currentAuthUser(c)
	var req mutate.WriteSQLPreviewRequest
	if !bindJSONBody(c, &req) {
		return
	}
	res, err := d.mutateSvc.PreviewWriteSQL(c.Request.Context(), user, c.Param("id"), req)
	if err != nil {
		writeMutateError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func (d *phase2Deps) handleExecuteWriteSQL(c *gin.Context) {
	user, _ := currentAuthUser(c)
	var req mutate.WriteSQLExecuteRequest
	if !bindJSONBody(c, &req) {
		return
	}
	res, err := d.mutateSvc.ExecuteWriteSQL(c.Request.Context(), user, c.Param("id"), requestIDFromGin(c), req)
	if err != nil {
		writeMutateError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func (d *phase2Deps) handleBeginTx(c *gin.Context) {
	user, _ := currentAuthUser(c)
	var req mutate.BeginTxRequest
	if c.Request.ContentLength > 0 {
		if !bindJSONBody(c, &req) {
			return
		}
	}
	res, err := d.mutateSvc.BeginTx(c.Request.Context(), user, c.Param("id"), requestIDFromGin(c), req)
	if err != nil {
		writeMutateError(c, err)
		return
	}
	c.JSON(http.StatusCreated, res)
}

func (d *phase2Deps) handleGetTx(c *gin.Context) {
	user, _ := currentAuthUser(c)
	res, err := d.mutateSvc.GetTx(user, c.Param("id"), c.Param("txId"))
	if err != nil {
		writeMutateError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func (d *phase2Deps) handleCommitTx(c *gin.Context) {
	user, _ := currentAuthUser(c)
	res, err := d.mutateSvc.CommitTx(c.Request.Context(), user, c.Param("id"), requestIDFromGin(c), c.Param("txId"))
	if err != nil {
		writeMutateError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func (d *phase2Deps) handleRollbackTx(c *gin.Context) {
	user, _ := currentAuthUser(c)
	res, err := d.mutateSvc.RollbackTx(c.Request.Context(), user, c.Param("id"), requestIDFromGin(c), c.Param("txId"))
	if err != nil {
		writeMutateError(c, err)
		return
	}
	c.JSON(http.StatusOK, res)
}

func writeMutateError(c *gin.Context, err error) {
	var ce *mutate.ConflictError
	if errors.As(err, &ce) {
		cols := ce.Columns
		if cols == nil {
			cols = []string{}
		}
		reqID, _ := c.Get(ContextKeyRequestID)
		reqIDStr, _ := reqID.(string)
		c.AbortWithStatusJSON(http.StatusConflict, gin.H{
			"error": ErrorDetail{
				Code:      ErrStaleRow,
				Message:   ce.Error(),
				RequestID: reqIDStr,
			},
			"conflict_columns": cols,
		})
		return
	}

	switch {
	case errors.Is(err, mutate.ErrInvalidMutation):
		WriteError(c, http.StatusBadRequest, ErrBadRequest, err.Error())
	case errors.Is(err, connections.ErrWriteAccessDenied),
		errors.Is(err, mutate.ErrInvalidConfirmation),
		errors.Is(err, mutate.ErrTxForbidden):
		WriteError(c, http.StatusForbidden, ErrPermissionDenied, err.Error())
	case errors.Is(err, mutate.ErrTxNotFound):
		WriteError(c, http.StatusNotFound, ErrNotFound, err.Error())
	case errors.Is(err, mutate.ErrRowConflict),
		errors.Is(err, mutate.ErrAmbiguousRow),
		errors.Is(err, mutate.ErrConfirmationReplayed),
		errors.Is(err, mutate.ErrTxClosed):
		WriteError(c, http.StatusConflict, ErrStaleRow, err.Error())
	case errors.Is(err, mutate.ErrKeylessTableReadOnly),
		errors.Is(err, mutate.ErrUnsupportedDDL),
		errors.Is(err, connections.ErrWriteIdentityRequired):
		WriteError(c, http.StatusUnprocessableEntity, ErrUnsupportedFeature, err.Error())
	case errors.Is(err, mutate.ErrTxCapacityExceeded):
		WriteError(c, http.StatusTooManyRequests, ErrRateLimited, err.Error())
	case errors.Is(err, mutate.ErrWriteOutcomeUnknown):
		WriteError(c, http.StatusGatewayTimeout, ErrQueryTimeout, err.Error())
	default:
		if strings.Contains(strings.ToLower(err.Error()), "foreign key constraint") {
			WriteError(c, http.StatusConflict, ErrConflict, "Operation blocked by a foreign key constraint on a related table.")
			return
		}
		writeDomainError(c, err)
	}
}
