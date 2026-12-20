package http

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"task-tracker/internal/domain"
)

//go:generate go tool mockgen -source=handler.go -destination=mock/mock_transport.go -package=mock_transport

type TaskService interface {
	Create(ctx context.Context, title, description string) (domain.Task, error)
	Get(ctx context.Context, id domain.TaskID) (domain.Task, error)
	List(ctx context.Context, f domain.TaskFilter) ([]domain.Task, int, error)
	Update(ctx context.Context, id domain.TaskID, title, description *string) (domain.Task, error)
	ChangeStatus(ctx context.Context, id domain.TaskID, next domain.Status) (domain.Task, error)
	History(ctx context.Context, taskID domain.TaskID, p domain.Page) ([]domain.Event, int, error)
	Delete(ctx context.Context, id domain.TaskID) error
	AddComment(ctx context.Context, taskID domain.TaskID, author, body string) (domain.Comment, error)
	ListComments(ctx context.Context, taskID domain.TaskID, p domain.Page) ([]domain.Comment, int, error)
	DeleteComment(ctx context.Context, id domain.CommentID) error
}

type Pinger interface {
	PingContext(ctx context.Context) error
}

type Handler struct {
	svc  TaskService
	ping Pinger
	log  *slog.Logger
}

func NewHandler(svc TaskService, ping Pinger, log *slog.Logger) *Handler {
	return &Handler{svc: svc, ping: ping, log: log}
}

func (h *Handler) createTask(w http.ResponseWriter, r *http.Request) {
	var req createTaskRequest
	if err := decode(r, &req); err != nil {
		h.fail(w, err)
		return
	}
	if err := req.Validate(); err != nil {
		h.fail(w, err)
		return
	}
	task, err := h.svc.Create(r.Context(), strings.TrimSpace(req.Title), req.Description)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeData(w, http.StatusCreated, toTaskResponse(task))
}

func (h *Handler) listTasks(w http.ResponseWriter, r *http.Request) {
	q, page, err := parseListQuery(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	var status domain.Status
	if v := q.Get("status"); v != "" {
		status = domain.Status(v)
		if !status.Valid() {
			h.fail(w, &domain.ValidationError{Field: "status", Message: "must be one of todo, in_progress, done"})
			return
		}
	}
	tasks, total, err := h.svc.List(r.Context(), domain.TaskFilter{Status: status, Page: page})
	if err != nil {
		h.fail(w, err)
		return
	}
	writeList(w, toTaskResponses(tasks), meta{Total: total, Limit: page.Limit, Offset: page.Offset})
}

func (h *Handler) getTask(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	task, err := h.svc.Get(r.Context(), domain.TaskID(id))
	if err != nil {
		h.fail(w, err)
		return
	}
	writeData(w, http.StatusOK, toTaskResponse(task))
}

func (h *Handler) updateTask(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	var req updateTaskRequest
	if err := decode(r, &req); err != nil {
		h.fail(w, err)
		return
	}
	if err := req.Validate(); err != nil {
		h.fail(w, err)
		return
	}
	title := req.Title
	if title != nil {
		trimmed := strings.TrimSpace(*title)
		title = &trimmed
	}
	task, err := h.svc.Update(r.Context(), domain.TaskID(id), title, req.Description)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeData(w, http.StatusOK, toTaskResponse(task))
}

func (h *Handler) changeStatus(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	var req changeStatusRequest
	if err := decode(r, &req); err != nil {
		h.fail(w, err)
		return
	}
	if err := req.Validate(); err != nil {
		h.fail(w, err)
		return
	}
	task, err := h.svc.ChangeStatus(r.Context(), domain.TaskID(id), req.Status)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeData(w, http.StatusOK, toTaskResponse(task))
}

func (h *Handler) history(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	_, page, err := parseListQuery(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	events, total, err := h.svc.History(r.Context(), domain.TaskID(id), page)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeList(w, events, meta{Total: total, Limit: page.Limit, Offset: page.Offset})
}

func (h *Handler) deleteTask(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	if err := h.svc.Delete(r.Context(), domain.TaskID(id)); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) addComment(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	var req createCommentRequest
	if err := decode(r, &req); err != nil {
		h.fail(w, err)
		return
	}
	if err := req.Validate(); err != nil {
		h.fail(w, err)
		return
	}
	c, err := h.svc.AddComment(r.Context(), domain.TaskID(id), strings.TrimSpace(req.Author), req.Body)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeData(w, http.StatusCreated, toCommentResponse(c))
}

func (h *Handler) listComments(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	_, page, err := parseListQuery(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	comments, total, err := h.svc.ListComments(r.Context(), domain.TaskID(id), page)
	if err != nil {
		h.fail(w, err)
		return
	}
	writeList(w, toCommentResponses(comments), meta{Total: total, Limit: page.Limit, Offset: page.Offset})
}

func (h *Handler) deleteComment(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	if err := h.svc.DeleteComment(r.Context(), domain.CommentID(id)); err != nil {
		h.fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if err := h.ping.PingContext(ctx); err != nil {
		h.log.Error("database ping failed", "error", err)
		writeError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	writeData(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	status, msg := errorStatus(err)
	if status >= http.StatusInternalServerError {
		h.log.Error("request failed", "error", err)
	} else {
		h.log.Warn("request rejected", "status", status, "error", err)
	}
	writeError(w, status, msg)
}

func decode(r *http.Request, dst any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil || dec.Decode(&struct{}{}) != io.EOF {
		return &domain.ValidationError{Field: "body", Message: "must contain a single valid JSON object"}
	}
	return nil
}

func parseID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, &domain.ValidationError{Field: "id", Message: "must be a positive integer"}
	}
	return id, nil
}

func parseListQuery(r *http.Request) (url.Values, domain.Page, error) {
	p := domain.Page{Limit: 20, Offset: 0}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, p, &domain.ValidationError{Field: "query", Message: "contains invalid URL encoding"}
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			return nil, p, &domain.ValidationError{Field: "limit", Message: "must be between 1 and 100"}
		}
		p.Limit = n
	}
	if v := q.Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return nil, p, &domain.ValidationError{Field: "offset", Message: "must be zero or greater"}
		}
		p.Offset = n
	}
	return q, p, nil
}

func validateText(field, value string, maxLength int) error {
	if strings.ContainsRune(value, '\x00') {
		return &domain.ValidationError{Field: field, Message: "must not contain a null character"}
	}
	if utf8.RuneCountInString(value) > maxLength {
		return &domain.ValidationError{Field: field, Message: "must be at most " + strconv.Itoa(maxLength) + " characters"}
	}
	return nil
}

type createTaskRequest struct {
	Title       string `json:"title"`
	Description string `json:"description"`
}

func (r createTaskRequest) Validate() error {
	title := strings.TrimSpace(r.Title)
	if title == "" {
		return &domain.ValidationError{Field: "title", Message: "is required"}
	}
	if err := validateText("title", title, 200); err != nil {
		return err
	}
	return validateText("description", r.Description, 2000)
}

type updateTaskRequest struct {
	Title       *string `json:"title"`
	Description *string `json:"description"`
}

func (r updateTaskRequest) Validate() error {
	if r.Title == nil && r.Description == nil {
		return &domain.ValidationError{Field: "body", Message: "must contain title or description"}
	}
	if r.Title != nil {
		title := strings.TrimSpace(*r.Title)
		if title == "" {
			return &domain.ValidationError{Field: "title", Message: "must not be empty"}
		}
		if err := validateText("title", title, 200); err != nil {
			return err
		}
	}
	if r.Description != nil {
		return validateText("description", *r.Description, 2000)
	}
	return nil
}

type changeStatusRequest struct {
	Status domain.Status `json:"status"`
}

func (r changeStatusRequest) Validate() error {
	if !r.Status.Valid() {
		return &domain.ValidationError{Field: "status", Message: "must be one of todo, in_progress, done"}
	}
	return nil
}

type createCommentRequest struct {
	Author string `json:"author"`
	Body   string `json:"body"`
}

func (r createCommentRequest) Validate() error {
	author := strings.TrimSpace(r.Author)
	if author == "" {
		return &domain.ValidationError{Field: "author", Message: "is required"}
	}
	if err := validateText("author", author, 100); err != nil {
		return err
	}
	if strings.TrimSpace(r.Body) == "" {
		return &domain.ValidationError{Field: "body", Message: "is required"}
	}
	return validateText("body", r.Body, 2000)
}
