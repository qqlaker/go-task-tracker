package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"task-tracker/internal/domain"
	"task-tracker/internal/service"
	mock_service "task-tracker/internal/service/mock"
)

func newService(t *testing.T) (*service.TaskService, *mock_service.MockTaskRepository) {
	ctrl := gomock.NewController(t)
	repo := mock_service.NewMockTaskRepository(ctrl)
	return service.NewTaskService(repo), repo
}

func TestCreate(t *testing.T) {
	svc, repo := newService(t)
	repo.EXPECT().Create(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, task *domain.Task) error {
		task.ID = 1
		task.Status = domain.StatusTodo
		return nil
	})

	task, err := svc.Create(context.Background(), "write report", "")
	require.NoError(t, err)
	assert.Equal(t, domain.TaskID(1), task.ID)
	assert.Equal(t, domain.StatusTodo, task.Status)
}

func TestCreateRepoError(t *testing.T) {
	svc, repo := newService(t)
	repo.EXPECT().Create(gomock.Any(), gomock.Any()).Return(errors.New("db down"))

	_, err := svc.Create(context.Background(), "title", "")
	require.Error(t, err)
}

func TestGetNotFound(t *testing.T) {
	svc, repo := newService(t)
	repo.EXPECT().GetByID(gomock.Any(), domain.TaskID(7)).Return(domain.Task{}, &domain.NotFoundError{Resource: "task", ID: 7})

	_, err := svc.Get(context.Background(), 7)
	var nf *domain.NotFoundError
	require.ErrorAs(t, err, &nf)
}

func TestChangeStatusLegal(t *testing.T) {
	svc, repo := newService(t)
	repo.EXPECT().GetByID(gomock.Any(), domain.TaskID(1)).Return(domain.Task{ID: 1, Status: domain.StatusTodo}, nil)
	updated := domain.Task{ID: 1, Status: domain.StatusInProgress, Title: "new title"}
	repo.EXPECT().UpdateStatus(gomock.Any(), domain.TaskID(1), domain.StatusTodo, domain.StatusInProgress).
		Return(updated, nil)

	task, err := svc.ChangeStatus(context.Background(), 1, domain.StatusInProgress)
	require.NoError(t, err)
	assert.Equal(t, updated, task)
}

func TestChangeStatusConcurrentUpdate(t *testing.T) {
	svc, repo := newService(t)
	repo.EXPECT().GetByID(gomock.Any(), domain.TaskID(1)).Return(domain.Task{ID: 1, Status: domain.StatusInProgress}, nil)
	repo.EXPECT().UpdateStatus(gomock.Any(), domain.TaskID(1), domain.StatusInProgress, domain.StatusDone).
		Return(domain.Task{}, &domain.ConflictError{Message: "task changed"})

	_, err := svc.ChangeStatus(t.Context(), 1, domain.StatusDone)
	var conflict *domain.ConflictError
	require.ErrorAs(t, err, &conflict)
}

func TestChangeStatusIllegal(t *testing.T) {
	svc, repo := newService(t)
	repo.EXPECT().GetByID(gomock.Any(), domain.TaskID(1)).Return(domain.Task{ID: 1, Status: domain.StatusTodo}, nil)

	_, err := svc.ChangeStatus(context.Background(), 1, domain.StatusDone)
	var ce *domain.ConflictError
	require.ErrorAs(t, err, &ce)
}

func TestChangeStatusNotFound(t *testing.T) {
	svc, repo := newService(t)
	repo.EXPECT().GetByID(gomock.Any(), domain.TaskID(1)).Return(domain.Task{}, &domain.NotFoundError{Resource: "task", ID: 1})

	_, err := svc.ChangeStatus(context.Background(), 1, domain.StatusInProgress)
	var nf *domain.NotFoundError
	require.ErrorAs(t, err, &nf)
}

func TestUpdate(t *testing.T) {
	svc, repo := newService(t)
	title := "new title"
	repo.EXPECT().Update(gomock.Any(), domain.TaskID(1), &title, nil).
		Return(domain.Task{ID: 1, Title: title, Description: "old"}, nil)

	task, err := svc.Update(context.Background(), 1, &title, nil)
	require.NoError(t, err)
	assert.Equal(t, "new title", task.Title)
	assert.Equal(t, "old", task.Description)
}

func TestList(t *testing.T) {
	svc, repo := newService(t)
	repo.EXPECT().List(gomock.Any(), gomock.Any()).Return([]domain.Task{{ID: 1}, {ID: 2}}, 2, nil)

	tasks, total, err := svc.List(context.Background(), domain.TaskFilter{Page: domain.Page{Limit: 20}})
	require.NoError(t, err)
	assert.Equal(t, 2, total)
	assert.Len(t, tasks, 2)
}

func TestDelete(t *testing.T) {
	svc, repo := newService(t)
	repo.EXPECT().Delete(gomock.Any(), domain.TaskID(1)).Return(nil)
	require.NoError(t, svc.Delete(context.Background(), 1))
}

func TestAddComment(t *testing.T) {
	svc, repo := newService(t)
	repo.EXPECT().AddComment(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, c *domain.Comment) error {
		c.ID = 5
		return nil
	})

	c, err := svc.AddComment(context.Background(), 1, "alice", "looks good")
	require.NoError(t, err)
	assert.Equal(t, domain.CommentID(5), c.ID)
	assert.Equal(t, domain.TaskID(1), c.TaskID)
}

func TestAddCommentTaskNotFound(t *testing.T) {
	svc, repo := newService(t)
	repo.EXPECT().AddComment(gomock.Any(), &domain.Comment{TaskID: 1, Author: "alice", Body: "hi"}).
		Return(&domain.NotFoundError{Resource: "task", ID: 1})

	_, err := svc.AddComment(context.Background(), 1, "alice", "hi")
	var nf *domain.NotFoundError
	require.ErrorAs(t, err, &nf)
}

func TestListCommentsTaskNotFound(t *testing.T) {
	svc, repo := newService(t)
	repo.EXPECT().GetByID(gomock.Any(), domain.TaskID(1)).Return(domain.Task{}, &domain.NotFoundError{Resource: "task", ID: 1})
	_, _, err := svc.ListComments(t.Context(), 1, domain.Page{Limit: 20})
	var nf *domain.NotFoundError
	require.ErrorAs(t, err, &nf)
}

func TestListComments(t *testing.T) {
	svc, repo := newService(t)
	repo.EXPECT().GetByID(gomock.Any(), domain.TaskID(1)).Return(domain.Task{ID: 1}, nil)
	repo.EXPECT().ListComments(gomock.Any(), domain.TaskID(1), gomock.Any()).Return([]domain.Comment{{ID: 1}}, 1, nil)

	comments, total, err := svc.ListComments(context.Background(), 1, domain.Page{Limit: 20})
	require.NoError(t, err)
	assert.Equal(t, 1, total)
	assert.Len(t, comments, 1)
}

func TestDeleteComment(t *testing.T) {
	svc, repo := newService(t)
	repo.EXPECT().DeleteComment(gomock.Any(), domain.CommentID(3)).Return(nil)
	require.NoError(t, svc.DeleteComment(context.Background(), 3))
}

func TestHistory(t *testing.T) {
	svc, repo := newService(t)
	page := domain.Page{Limit: 5}
	events := []domain.Event{{ID: 2, TaskID: 1}}
	repo.EXPECT().GetByID(gomock.Any(), domain.TaskID(1)).Return(domain.Task{ID: 1}, nil)
	repo.EXPECT().History(gomock.Any(), domain.TaskID(1), page).Return(events, 1, nil)
	got, total, err := svc.History(t.Context(), 1, page)
	require.NoError(t, err)
	require.Equal(t, events, got)
	require.Equal(t, 1, total)

	missing := &domain.NotFoundError{Resource: "task", ID: 2}
	repo.EXPECT().GetByID(gomock.Any(), domain.TaskID(2)).Return(domain.Task{}, missing)
	_, _, err = svc.History(t.Context(), 2, page)
	require.ErrorIs(t, err, missing)
}
