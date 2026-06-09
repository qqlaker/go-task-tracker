package http

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"task-tracker/internal/domain"
)

//go:generate go tool mockgen -source=handler.go -destination=mock/mock_transport.go -package=mock_transport

type TaskService interface {
	Create(ctx context.Context, title, description string) (domain.Task, error)
	Get(ctx context.Context, id domain.TaskID) (domain.Task, error)
	List(ctx context.Context, f domain.TaskFilter) ([]domain.Task, int, error)
	Update(ctx context.Context, id domain.TaskID, title, description *string) (domain.Task, error)
	ChangeStatus(ctx context.Context, id domain.TaskID, next domain.Status) (domain.Task, error)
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
	page, err := parsePage(r)
	if err != nil {
		h.fail(w, err)
		return
	}
	var status domain.Status
	if v := r.URL.Query().Get("status"); v != "" {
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
	page, err := parsePage(r)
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
	if err := h.ping.PingContext(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	writeData(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *Handler) fail(w http.ResponseWriter, err error) {
	status, msg := errorStatus(err)
	if status >= http.StatusInternalServerError {
		h.log.Error("request failed", "error", err)
	}
	writeError(w, status, msg)
}

func decode(r *http.Request, dst any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return &domain.ValidationError{Field: "body", Message: "must be valid JSON"}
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

func parsePage(r *http.Request) (domain.Page, error) {
	p := domain.Page{Limit: 20, Offset: 0}
	q := r.URL.Query()
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			return p, &domain.ValidationError{Field: "limit", Message: "must be between 1 and 100"}
		}
		p.Limit = n
	}
	if v := q.Get("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return p, &domain.ValidationError{Field: "offset", Message: "must be zero or greater"}
		}
		p.Offset = n
	}
	return p, nil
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
	if len(title) > 200 {
		return &domain.ValidationError{Field: "title", Message: "must be at most 200 characters"}
	}
	if len(r.Description) > 2000 {
		return &domain.ValidationError{Field: "description", Message: "must be at most 2000 characters"}
	}
	return nil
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
		if len(title) > 200 {
			return &domain.ValidationError{Field: "title", Message: "must be at most 200 characters"}
		}
	}
	if r.Description != nil && len(*r.Description) > 2000 {
		return &domain.ValidationError{Field: "description", Message: "must be at most 2000 characters"}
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
	if strings.TrimSpace(r.Author) == "" {
		return &domain.ValidationError{Field: "author", Message: "is required"}
	}
	if len(r.Author) > 100 {
		return &domain.ValidationError{Field: "author", Message: "must be at most 100 characters"}
	}
	if strings.TrimSpace(r.Body) == "" {
		return &domain.ValidationError{Field: "body", Message: "is required"}
	}
	if len(r.Body) > 2000 {
		return &domain.ValidationError{Field: "body", Message: "must be at most 2000 characters"}
	}
	return nil
}
