package http_test

import (
	"bytes"
	"context"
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
	return serverWithLog(t, io.Discard)
}

func serverWithLog(t *testing.T, log io.Writer) (http.Handler, *mock_transport.MockTaskService, *mock_transport.MockPinger) {
	ctrl := gomock.NewController(t)
	svc := mock_transport.NewMockTaskService(ctrl)
	ping := mock_transport.NewMockPinger(ctrl)
	h := transporthttp.NewHandler(svc, ping, slog.New(slog.NewTextHandler(log, nil)))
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

func TestGetTaskAndChangeStatus(t *testing.T) {
	router, svc, _ := newServer(t)
	task := domain.Task{ID: 1, Status: domain.StatusTodo}
	svc.EXPECT().Get(gomock.Any(), task.ID).Return(task, nil)
	w := do(router, "GET", "/api/v1/tasks/1", "")
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"status":"todo"`)

	task.Status = domain.StatusInProgress
	svc.EXPECT().ChangeStatus(gomock.Any(), task.ID, task.Status).Return(task, nil)
	w = do(router, "PATCH", "/api/v1/tasks/1/status", `{"status":"in_progress"}`)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"status":"in_progress"`)
}

func TestGetTaskBadID(t *testing.T) {
	router, _, _ := newServer(t)
	w := do(router, http.MethodGet, "/api/v1/tasks/abc", "")
	require.Equal(t, http.StatusBadRequest, w.Code)
}

func TestHistory(t *testing.T) {
	router, svc, _ := newServer(t)
	events := []domain.Event{{ID: 12, Type: domain.EventTaskStatusChanged, TaskID: 7, Status: domain.StatusDone}}
	svc.EXPECT().History(gomock.Any(), domain.TaskID(7), domain.Page{Limit: 2, Offset: 2}).
		Return(events, 3, nil)
	w := do(router, "GET", "/api/v1/tasks/7/history?limit=2&offset=2", "")
	require.Equal(t, http.StatusOK, w.Code)
	require.JSONEq(t, `{
		"data":[{"event_id":12,"type":"task.status_changed","task_id":7,"status":"done","occurred_at":"0001-01-01T00:00:00Z"}],
		"meta":{"total":3,"limit":2,"offset":2}
	}`, w.Body.String())
	svc.EXPECT().History(gomock.Any(), domain.TaskID(9), domain.Page{Limit: 20}).
		Return(nil, 0, &domain.NotFoundError{Resource: "task", ID: 9})
	require.Equal(t, 404, do(router, "GET", "/api/v1/tasks/9/history", "").Code)
}

func TestRequestHasDeadline(t *testing.T) {
	router, svc, _ := newServer(t)
	svc.EXPECT().Get(gomock.Any(), domain.TaskID(7)).DoAndReturn(func(ctx context.Context, id domain.TaskID) (domain.Task, error) {
		_, ok := ctx.Deadline()
		require.True(t, ok)
		return domain.Task{}, context.DeadlineExceeded
	})
	w := do(router, "GET", "/api/v1/tasks/7", "")
	require.Equal(t, http.StatusGatewayTimeout, w.Code)
	require.JSONEq(t, `{"error":{"code":504,"message":"request timed out"}}`, w.Body.String())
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
	require.JSONEq(t, `{"error":{"code":503,"message":"database unavailable"}}`, w.Body.String())
}

func TestInvalidInputRejectedBeforeService(t *testing.T) {
	const tasks = "/api/v1/tasks"
	const comments = tasks + "/1/comments"
	long := strings.Repeat("я", 2001)
	for _, tt := range []struct{ name, method, path, body string }{
		{"unknown field", "POST", tasks, `{"title":"t","other":1}`},
		{"multiple objects", "POST", tasks, `{"title":"t"} {}`},
		{"trailing data", "POST", tasks, `{"title":"t"} bad`},
		{"NUL in title", "POST", tasks, `{"title":"A\u0000B"}`},
		{"NUL in description", "POST", tasks, `{"title":"ok","description":"\u0000"}`},
		{"NUL in patch title", "PATCH", tasks + "/1", `{"title":"A\u0000B"}`},
		{"NUL in patch description", "PATCH", tasks + "/1", `{"description":"\u0000"}`},
		{"NUL in author", "POST", comments, `{"author":"A\u0000B","body":"ok"}`},
		{"NUL in comment", "POST", comments, `{"author":"a","body":"A\u0000B"}`},
		{"long title", "POST", tasks, `{"title":"` + long + `"}`},
		{"long description", "POST", tasks, `{"title":"t","description":"` + long + `"}`},
		{"empty patch", "PATCH", tasks + "/1", `{}`},
		{"bad patch JSON", "PATCH", tasks + "/1", `{"title":1}`},
		{"blank title", "PATCH", tasks + "/1", `{"title":"   "}`},
		{"long patch title", "PATCH", tasks + "/1", `{"title":"` + long + `"}`},
		{"long patch description", "PATCH", tasks + "/1", `{"description":"` + long + `"}`},
		{"invalid status", "PATCH", tasks + "/1/status", `{"status":"archived"}`},
		{"bad status JSON", "PATCH", tasks + "/1/status", `{"status":1}`},
		{"bad comment JSON", "POST", comments, `{"author":1}`},
		{"missing author", "POST", comments, `{"body":"ok"}`},
		{"long author", "POST", comments, `{"author":"` + long + `","body":"ok"}`},
		{"blank comment", "POST", comments, `{"author":"a","body":" "}`},
		{"long comment", "POST", comments, `{"author":"a","body":"` + long + `"}`},
		{"zero id", "DELETE", tasks + "/0", ""},
		{"bad patch id", "PATCH", tasks + "/x", `{}`},
		{"bad status id", "PATCH", tasks + "/x/status", `{}`},
		{"bad comment task id", "POST", tasks + "/x/comments", `{}`},
		{"bad comments id", "GET", tasks + "/x/comments", ""},
		{"bad history id", "GET", tasks + "/x/history", ""},
		{"bad history page", "GET", tasks + "/1/history?offset=-1", ""},
		{"negative id", "DELETE", "/api/v1/comments/-1", ""},
		{"zero limit", "GET", tasks + "?limit=0", ""},
		{"large limit", "GET", comments + "?limit=101", ""},
		{"bad limit", "GET", tasks + "?limit=abc", ""},
		{"negative offset", "GET", comments + "?offset=-1", ""},
		{"malformed status", "GET", tasks + "?limit=1&status=done%", ""},
		{"malformed limit", "GET", tasks + "?limit=%xy", ""},
		{"malformed offset", "GET", comments + "?offset=%", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			router, _, _ := newServer(t)
			w := do(router, tt.method, tt.path, tt.body)
			require.Equal(t, http.StatusBadRequest, w.Code)
			require.Equal(t, "application/json", w.Header().Get("Content-Type"))
			var resp struct {
				Error struct {
					Code    int
					Message string
				}
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
			require.Equal(t, w.Code, resp.Error.Code)
			require.NotEmpty(t, resp.Error.Message)
		})
	}
}

func TestUnicodeTitleLimit(t *testing.T) {
	router, svc, _ := newServer(t)
	title := strings.Repeat("я", 200)
	svc.EXPECT().Create(gomock.Any(), title, "").Return(domain.Task{ID: 1, Title: title}, nil)
	w := do(router, "POST", "/api/v1/tasks", `{"title":"  `+title+`  "}`)
	require.Equal(t, http.StatusCreated, w.Code)
}

func TestTaskFilterAndEmptyPage(t *testing.T) {
	router, svc, _ := newServer(t)
	filter := domain.TaskFilter{Status: domain.StatusDone, Page: domain.Page{Limit: 100, Offset: 3}}
	svc.EXPECT().List(gomock.Any(), filter).Return(nil, 2, nil)
	w := do(router, "GET", "/api/v1/tasks?status=done&limit=100&offset=3", "")
	require.Equal(t, http.StatusOK, w.Code)
	require.JSONEq(t, `{"data":[],"meta":{"total":2,"limit":100,"offset":3}}`, w.Body.String())
}

func TestListAndDeleteComments(t *testing.T) {
	router, svc, _ := newServer(t)
	comments := []domain.Comment{{ID: 8, TaskID: 7, Author: "Anna", Body: "ok"}}
	svc.EXPECT().ListComments(gomock.Any(), domain.TaskID(7), domain.Page{Limit: 1, Offset: 2}).
		Return(comments, 3, nil)
	w := do(router, "GET", "/api/v1/tasks/7/comments?limit=1&offset=2", "")
	require.Equal(t, http.StatusOK, w.Code)
	require.JSONEq(t, `{
		"data":[{"id":8,"task_id":7,"author":"Anna","body":"ok","created_at":"0001-01-01T00:00:00Z"}],
		"meta":{"total":3,"limit":1,"offset":2}
	}`, w.Body.String())

	svc.EXPECT().DeleteComment(gomock.Any(), domain.CommentID(8)).Return(nil)
	w = do(router, "DELETE", "/api/v1/comments/8", "")
	require.Equal(t, http.StatusNoContent, w.Code)
	require.Empty(t, w.Body.String())
}

func TestRouteErrors(t *testing.T) {
	var log bytes.Buffer
	router, _, _ := serverWithLog(t, &log)
	for _, path := range []string{"/missing", "/api//v1/tasks", "/api/./v1/tasks", "/api/v1/../tasks"} {
		log.Reset()
		w := do(router, "GET", path, "")
		require.Equal(t, http.StatusNotFound, w.Code)
		require.JSONEq(t, `{"error":{"code":404,"message":"route not found"}}`, w.Body.String())
		require.Contains(t, log.String(), "status=404")
	}
	w := do(router, "PUT", "/api/v1/tasks/1", "")
	require.Equal(t, http.StatusMethodNotAllowed, w.Code)
	require.Equal(t, "DELETE, GET, HEAD, PATCH", w.Header().Get("Allow"))
	require.JSONEq(t, `{"error":{"code":405,"message":"method not allowed"}}`, w.Body.String())
	require.Contains(t, log.String(), "status=405")
}

func TestInternalErrorLoggedAndHiddenFromClient(t *testing.T) {
	var log bytes.Buffer
	router, svc, _ := serverWithLog(t, &log)
	svc.EXPECT().Get(gomock.Any(), domain.TaskID(1)).Return(domain.Task{}, errors.New("db down"))
	w := do(router, "GET", "/api/v1/tasks/1", "")
	require.Equal(t, http.StatusInternalServerError, w.Code)
	require.JSONEq(t, `{"error":{"code":500,"message":"internal error"}}`, w.Body.String())
	require.Contains(t, log.String(), "db down")
}
