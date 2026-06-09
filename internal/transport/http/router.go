package http

import "net/http"

func NewRouter(h *Handler) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/tasks", h.createTask)
	mux.HandleFunc("GET /api/v1/tasks", h.listTasks)
	mux.HandleFunc("GET /api/v1/tasks/{id}", h.getTask)
	mux.HandleFunc("PATCH /api/v1/tasks/{id}", h.updateTask)
	mux.HandleFunc("PATCH /api/v1/tasks/{id}/status", h.changeStatus)
	mux.HandleFunc("DELETE /api/v1/tasks/{id}", h.deleteTask)
	mux.HandleFunc("POST /api/v1/tasks/{id}/comments", h.addComment)
	mux.HandleFunc("GET /api/v1/tasks/{id}/comments", h.listComments)
	mux.HandleFunc("DELETE /api/v1/comments/{id}", h.deleteComment)
	mux.HandleFunc("GET /healthz", h.health)
	return mux
}
