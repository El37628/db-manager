package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/db-manager/db-manager/internal/jobs"
	"github.com/db-manager/db-manager/internal/storage"
	"github.com/gin-gonic/gin"
)

const importOptionsLimit = 192 << 10
const importMultipartExtra = importOptionsLimit + 16<<10

func (d *phase2Deps) handleListJobs(c *gin.Context) {
	actor, _ := currentAuthUser(c)
	items, err := d.jobSvc.List(c.Request.Context(), actor)
	if err != nil {
		writeJobError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"jobs": items, "upload_limit": d.jobSvc.UploadLimit()})
}

func (d *phase2Deps) handleGetJob(c *gin.Context) {
	actor, _ := currentAuthUser(c)
	item, err := d.jobSvc.Get(c.Request.Context(), actor, c.Param("id"))
	if err != nil {
		writeJobError(c, err)
		return
	}
	c.JSON(http.StatusOK, item)
}

func (d *phase2Deps) handleExport(c *gin.Context) {
	var input jobs.ExportRequest
	if !bindJSONBody(c, &input) {
		return
	}
	actor, _ := currentAuthUser(c)
	item, err := d.jobSvc.SubmitExport(c.Request.Context(), actor, input)
	if err != nil {
		writeJobError(c, err)
		return
	}
	c.Header("Location", "/api/v1/jobs/"+item.ID)
	c.JSON(http.StatusAccepted, item)
}

func (d *phase2Deps) handleImportPreview(c *gin.Context) {
	d.handleCSVUpload(c, true)
}

func (d *phase2Deps) handleImport(c *gin.Context) {
	d.handleCSVUpload(c, false)
}

func (d *phase2Deps) handleCSVUpload(c *gin.Context, preview bool) {
	release, err := d.jobSvc.AcquireUpload()
	if err != nil {
		writeJobError(c, err)
		return
	}
	defer release()
	options, file, err := readCSVUpload(c.Request)
	if err != nil {
		writeJobError(c, err)
		return
	}
	actor, _ := currentAuthUser(c)
	if preview {
		result, err := d.jobSvc.PreviewImport(c.Request.Context(), actor, options, file)
		if err != nil {
			writeJobError(c, err)
			return
		}
		c.JSON(http.StatusOK, result)
		return
	}
	item, err := d.jobSvc.SubmitImport(c.Request.Context(), actor, options, file)
	if err != nil {
		writeJobError(c, err)
		return
	}
	c.Header("Location", "/api/v1/jobs/"+item.ID)
	c.JSON(http.StatusAccepted, item)
}

var errMultipartCSV = errors.New("send transfer options followed by one CSV file")

func readCSVUpload(r *http.Request) (jobs.ImportRequest, io.Reader, error) {
	var options jobs.ImportRequest
	reader, err := r.MultipartReader()
	if err != nil {
		return options, nil, errMultipartCSV
	}
	part, err := reader.NextRawPart()
	if err != nil {
		return options, nil, classifyMultipartError(err)
	}
	if part.FormName() != "options" || part.FileName() != "" || part.Header.Get("Content-Transfer-Encoding") != "" {
		return options, nil, errMultipartCSV
	}
	limit := &io.LimitedReader{R: part, N: importOptionsLimit + 1}
	decoder := json.NewDecoder(limit)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&options); err != nil {
		return options, nil, classifyMultipartError(err)
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF || limit.N == 0 {
		return options, nil, classifyMultipartError(err)
	}
	part, err = reader.NextRawPart()
	if err != nil {
		return options, nil, classifyMultipartError(err)
	}
	mediaType, _, err := mime.ParseMediaType(part.Header.Get("Content-Type"))
	if err != nil || part.FormName() != "file" || !strings.EqualFold(path.Ext(part.FileName()), ".csv") ||
		part.Header.Get("Content-Transfer-Encoding") != "" {
		return options, nil, errMultipartCSV
	}
	switch mediaType {
	case "text/csv", "application/csv", "application/octet-stream", "application/vnd.ms-excel":
	default:
		return options, nil, errMultipartCSV
	}
	return options, &singleCSVPart{part: part, reader: reader}, nil
}

func classifyMultipartError(err error) error {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return jobs.ErrUploadLimit
	}
	return errMultipartCSV
}

type singleCSVPart struct {
	part   *multipart.Part
	reader *multipart.Reader
}

func (p *singleCSVPart) Read(data []byte) (int, error) {
	n, err := p.part.Read(data)
	if err == io.EOF {
		_, err = p.reader.NextRawPart()
		if err == io.EOF {
			return n, io.EOF
		}
		return n, classifyMultipartError(err)
	}
	if err != nil || n == 0 {
		return n, classifyMultipartError(err)
	}
	return n, nil
}

func (d *phase2Deps) handleCancelJob(c *gin.Context) {
	actor, _ := currentAuthUser(c)
	item, err := d.jobSvc.Cancel(c.Request.Context(), actor, c.Param("id"))
	if err != nil {
		writeJobError(c, err)
		return
	}
	c.JSON(http.StatusOK, item)
}

func (d *phase2Deps) handleJobEvents(c *gin.Context) {
	actor, _ := currentAuthUser(c)
	ctx := c.Request.Context()
	id := c.Param("id")
	item, err := d.jobSvc.Get(ctx, actor, id)
	if err != nil {
		writeJobError(c, err)
		return
	}
	release, err := d.jobSvc.AcquireEvent()
	if err != nil {
		writeJobError(c, err)
		return
	}
	defer release()
	c.Header("Content-Type", "text/event-stream; charset=utf-8")
	c.Header("X-Accel-Buffering", "no")
	controller := http.NewResponseController(c.Writer)
	emit := func(v jobs.View) bool {
		data, err := json.Marshal(v)
		if err != nil {
			return false
		}
		_ = controller.SetWriteDeadline(time.Now().Add(3 * time.Second))
		_, err = fmt.Fprintf(c.Writer, "event: job\ndata: %s\n\n", data)
		return err == nil && controller.Flush() == nil
	}
	if !emit(item) || !item.Active() {
		return
	}
	sessionValue, ok := c.Get(ContextKeyAuthSession)
	session, isSession := sessionValue.(storage.Session)
	if !ok || !isSession {
		return
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	reconnect := time.NewTimer(18 * time.Second)
	defer reconnect.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-d.jobSvc.Done():
			return
		case <-reconnect.C:
			return
		case <-ticker.C:
			actor, err := d.authSvc.StreamActor(ctx, session)
			if err != nil {
				return
			}
			next, err := d.jobSvc.Get(ctx, actor, id)
			if err != nil || !emit(next) || !next.Active() {
				return
			}
		}
	}
}

func (d *phase2Deps) handleJobDownload(c *gin.Context) {
	actor, _ := currentAuthUser(c)
	file, err := d.jobSvc.OpenDownload(c.Request.Context(), actor, c.Param("id"))
	if err != nil {
		writeJobError(c, err)
		return
	}
	defer file.Close()
	c.Header("Content-Type", file.ContentType)
	c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": file.Name}))
	http.ServeContent(jobDownloadWriter{c.Writer}, c.Request, file.Name, time.Time{}, jobDownloadReader{c.Request.Context(), file})
}

type jobDownloadReader struct {
	ctx context.Context
	io.ReadSeeker
}

func (r jobDownloadReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.ReadSeeker.Read(p)
}

type jobDownloadWriter struct {
	http.ResponseWriter
}

func (w jobDownloadWriter) WriteHeader(status int) {
	w.Header().Set("Cache-Control", "no-store")
	w.ResponseWriter.WriteHeader(status)
}

func writeJobError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, errMultipartCSV):
		WriteError(c, http.StatusBadRequest, ErrBadRequest, "Send transfer options followed by one CSV file.")
	case errors.Is(err, jobs.ErrScope), errors.Is(err, jobs.ErrCSV), errors.Is(err, jobs.ErrMapping), errors.Is(err, jobs.ErrNoRows):
		WriteError(c, http.StatusBadRequest, ErrorCode(jobs.ProblemCode(err)), err.Error())
	case errors.Is(err, jobs.ErrUploadLimit):
		WriteError(c, http.StatusRequestEntityTooLarge, ErrPayloadTooLarge, err.Error())
	case errors.Is(err, jobs.ErrEngine), errors.Is(err, jobs.ErrRecordLimit):
		WriteError(c, http.StatusUnprocessableEntity, ErrorCode(jobs.ProblemCode(err)), err.Error())
	case errors.Is(err, jobs.ErrCapacity):
		WriteError(c, http.StatusTooManyRequests, ErrRateLimited, err.Error())
	case errors.Is(err, jobs.ErrQuota):
		WriteError(c, http.StatusInsufficientStorage, ErrorCode(jobs.ProblemCode(err)), err.Error())
	case errors.Is(err, jobs.ErrExpired):
		WriteError(c, http.StatusGone, ErrorCode(jobs.ProblemCode(err)), err.Error())
	case errors.Is(err, jobs.ErrChanged):
		WriteError(c, http.StatusConflict, ErrorCode(jobs.ProblemCode(err)), err.Error())
	default:
		writeDomainError(c, err)
	}
}
