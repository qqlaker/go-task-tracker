package http

import (
	"context"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"
)

func NewRouter(h *Handler) http.Handler {
	mux := http.NewServeMux()
	routeError := func(w http.ResponseWriter, r *http.Request, code int, message string) {
		h.log.Warn(message, "method", r.Method, "path", r.URL.Path, "status", code)
		writeError(w, code, message)
	}
	type methods map[string]http.HandlerFunc
	register := func(path string, handlers methods) {
		var allowed []string
		for method, handler := range handlers {
			mux.HandleFunc(method+" "+path, handler)
			allowed = append(allowed, method)
			if method == http.MethodGet {
				allowed = append(allowed, http.MethodHead)
			}
		}
		slices.Sort(allowed)
		// Без этого обработчика ServeMux вернёт ошибку 405 обычным текстом.
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Allow", strings.Join(allowed, ", "))
			routeError(w, r, http.StatusMethodNotAllowed, "method not allowed")
		})
	}
	register("/api/v1/tasks", methods{"GET": h.listTasks, "POST": h.createTask})
	register("/api/v1/tasks/{id}", methods{"GET": h.getTask, "PATCH": h.updateTask, "DELETE": h.deleteTask})
	register("/api/v1/tasks/{id}/status", methods{"PATCH": h.changeStatus})
	register("/api/v1/tasks/{id}/history", methods{"GET": h.history})
	register("/api/v1/tasks/{id}/comments", methods{"GET": h.listComments, "POST": h.addComment})
	register("/api/v1/comments/{id}", methods{"DELETE": h.deleteComment})
	register("/healthz", methods{"GET": h.health})
	notFound := func(w http.ResponseWriter, r *http.Request) {
		routeError(w, r, http.StatusNotFound, "route not found")
	}
	mux.HandleFunc("/", notFound)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Для путей с двойным слешем ServeMux по умолчанию делает редирект.
		if p := r.URL.EscapedPath(); path.Clean(p) != p {
			notFound(w, r)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		mux.ServeHTTP(w, r.WithContext(ctx))
	})
}
