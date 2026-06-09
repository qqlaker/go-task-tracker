package http_test

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"task-tracker/internal/domain"
	transporthttp "task-tracker/internal/transport/http"
	mock_transport "task-tracker/internal/transport/http/mock"
)

func newServer(t *testing.T) (http.Handler, *mock_transport.MockTaskService, *mock_transport.MockPinger) {
	ctrl := gomock.NewController(t)
	svc := mock_transport.NewMockTaskService(ctrl)
	ping := mock_transport.NewMockPinger(ctrl)
	h := transporthttp.NewHandler(svc, ping, slog.New(slog.NewTextHandler(io.Discard, nil)))
	return transporthttp.NewRouter(h), svc, ping
}

func do(router http.Handler, method, target, body string) *httptest.ResponseRecorder {
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, target, nil)
	} else {
		r = httptest.NewRequest(method, target, strings.NewReader(body))
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	return w
}

func TestCreateTask(t *testing.T) {
	router, svc, _ := newServer(t)
	svc.EXPECT().Create(gomock.Any(), "buy milk", "").
		Return(domain.Task{ID: 1, Title: "buy milk", Status: domain.StatusTodo}, nil)

	w := do(router, http.MethodPost, "/api/v1/tasks", `{"title":"buy milk"}`)
	require.Equal(t, http.StatusCreated, w.Code)

	var resp struct {
		Data struct {
			ID     int64  `json:"id"`
			Status string `json:"status"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, int64(1), resp.Data.ID)
	assert.Equal(t, "todo", resp.Data.Status)
}

func TestCreateTaskValidationError(t *testing.T) {
	router, _, _ := newServer(t)
	w := do(router, http.MethodPost, "/api/v1/tasks", `{"title":"   "}`)
	require.Equal(t, http.StatusBadRequest, w.Code)
	assert.Contains(t, w.Body.String(), "title")
}

func TestCreateTaskBadJSON(t *testing.T) {
	router, _, _ := newServer(t)
	w := do(router, http.MethodPost, "/api/v1/tasks", `{`)
	require.Equal(t, http.StatusBadRequest, w.Code)
}

func TestListTasks(t *testing.T) {
	router, svc, _ := newServer(t)
	svc.EXPECT().List(gomock.Any(), gomock.Any()).Return([]domain.Task{{ID: 1}, {ID: 2}}, 2, nil)

	w := do(router, http.MethodGet, "/api/v1/tasks", "")
	require.Equal(t, http.StatusOK, w.Code)

	var resp struct {
		Data []struct {
			ID int64 `json:"id"`
		} `json:"data"`
		Meta struct {
			Total int `json:"total"`
		} `json:"meta"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Len(t, resp.Data, 2)
	assert.Equal(t, 2, resp.Meta.Total)
}

func TestListTasksBadStatus(t *testing.T) {
	router, _, _ := newServer(t)
	w := do(router, http.MethodGet, "/api/v1/tasks?status=weird", "")
	require.Equal(t, http.StatusBadRequest, w.Code)
}

func TestGetTaskNotFound(t *testing.T) {
	router, svc, _ := newServer(t)
	svc.EXPECT().Get(gomock.Any(), domain.TaskID(99)).
		Return(domain.Task{}, &domain.NotFoundError{Resource: "task", ID: 99})

	w := do(router, http.MethodGet, "/api/v1/tasks/99", "")
	require.Equal(t, http.StatusNotFound, w.Code)
}

func TestGetTaskBadID(t *testing.T) {
	router, _, _ := newServer(t)
	w := do(router, http.MethodGet, "/api/v1/tasks/abc", "")
	require.Equal(t, http.StatusBadRequest, w.Code)
}

func TestUpdateTask(t *testing.T) {
	router, svc, _ := newServer(t)
	svc.EXPECT().Update(gomock.Any(), domain.TaskID(1), gomock.Any(), gomock.Any()).
		Return(domain.Task{ID: 1, Title: "new"}, nil)

	w := do(router, http.MethodPatch, "/api/v1/tasks/1", `{"title":"new"}`)
	require.Equal(t, http.StatusOK, w.Code)
}

func TestChangeStatusConflict(t *testing.T) {
	router, svc, _ := newServer(t)
	svc.EXPECT().ChangeStatus(gomock.Any(), domain.TaskID(1), domain.StatusDone).
		Return(domain.Task{}, &domain.ConflictError{Message: "cannot change status from todo to done"})

	w := do(router, http.MethodPatch, "/api/v1/tasks/1/status", `{"status":"done"}`)
	require.Equal(t, http.StatusConflict, w.Code)
}

func TestDeleteTask(t *testing.T) {
	router, svc, _ := newServer(t)
	svc.EXPECT().Delete(gomock.Any(), domain.TaskID(1)).Return(nil)

	w := do(router, http.MethodDelete, "/api/v1/tasks/1", "")
	require.Equal(t, http.StatusNoContent, w.Code)
}

func TestAddComment(t *testing.T) {
	router, svc, _ := newServer(t)
	svc.EXPECT().AddComment(gomock.Any(), domain.TaskID(1), "alice", "nice").
		Return(domain.Comment{ID: 7, TaskID: 1}, nil)

	w := do(router, http.MethodPost, "/api/v1/tasks/1/comments", `{"author":"alice","body":"nice"}`)
	require.Equal(t, http.StatusCreated, w.Code)
}

func TestHealthOK(t *testing.T) {
	router, _, ping := newServer(t)
	ping.EXPECT().PingContext(gomock.Any()).Return(nil)

	w := do(router, http.MethodGet, "/healthz", "")
	require.Equal(t, http.StatusOK, w.Code)
}

func TestHealthDown(t *testing.T) {
	router, _, ping := newServer(t)
	ping.EXPECT().PingContext(gomock.Any()).Return(errors.New("no db"))

	w := do(router, http.MethodGet, "/healthz", "")
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
}
