package postgres

import (
	"errors"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	"task-tracker/internal/domain"
)

func newRepo(t *testing.T) (*TaskRepo, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() {
		mock.ExpectClose()
		require.NoError(t, db.Close())
		require.NoError(t, mock.ExpectationsWereMet())
	})
	return NewTaskRepo(db), mock
}

func taskRows() *sqlmock.Rows {
	return sqlmock.NewRows([]string{"id", "title", "description", "status", "created_at", "updated_at"})
}

func TestOpenConfiguresPool(t *testing.T) {
	db, err := Open("postgres://localhost/tasktracker")
	require.NoError(t, err)
	defer db.Close()
	require.Equal(t, 25, db.Stats().MaxOpenConnections)
}

func TestCreateAndGetTask(t *testing.T) {
	repo, mock := newRepo(t)
	now := time.Now().UTC()
	task := domain.Task{Title: "Отчёт", Description: "К пятнице"}
	mock.ExpectQuery(`INSERT INTO tasks .* VALUES \(\$1, \$2\).*INSERT INTO task_outbox`).
		WithArgs(task.Title, task.Description, "task.created").
		WillReturnRows(sqlmock.NewRows([]string{"id", "status", "created_at", "updated_at"}).
			AddRow(7, "todo", now, now))
	require.NoError(t, repo.Create(t.Context(), &task))
	require.Equal(t, domain.TaskID(7), task.ID)
	require.Equal(t, domain.StatusTodo, task.Status)

	mock.ExpectQuery(`SELECT .* FROM tasks WHERE id = \$1`).WithArgs(7).
		WillReturnRows(taskRows().AddRow(7, task.Title, task.Description, "todo", now, now))
	got, err := repo.GetByID(t.Context(), 7)
	require.NoError(t, err)
	require.Equal(t, task, got)
}

func TestListFilteredPage(t *testing.T) {
	repo, mock := newRepo(t)
	now := time.Now()
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT count\(\*\) FROM tasks`).WithArgs("done").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(3))
	mock.ExpectQuery(`FROM tasks WHERE .*status = \$1.* LIMIT \$2 OFFSET \$3`).WithArgs("done", 2, 2).
		WillReturnRows(taskRows().AddRow(8, "last", "", "done", now, now)).RowsWillBeClosed()
	mock.ExpectCommit()

	tasks, total, err := repo.List(t.Context(), domain.TaskFilter{
		Status: domain.StatusDone, Page: domain.Page{Limit: 2, Offset: 2},
	})
	require.NoError(t, err)
	require.Equal(t, 3, total)
	require.Len(t, tasks, 1)
	require.Equal(t, domain.TaskID(8), tasks[0].ID)
}

func TestEmptyPageKeepsTotal(t *testing.T) {
	repo, mock := newRepo(t)
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT count\(\*\) FROM tasks`).WithArgs("").
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(3))
	mock.ExpectQuery(`SELECT .* FROM tasks`).WithArgs("", 2, 4).WillReturnRows(taskRows())
	mock.ExpectCommit()
	tasks, total, err := repo.List(t.Context(), domain.TaskFilter{Page: domain.Page{Limit: 2, Offset: 4}})
	require.NoError(t, err)
	require.Equal(t, []domain.Task{}, tasks)
	require.Equal(t, 3, total)
}

func TestPageQueryErrorRollsBack(t *testing.T) {
	repo, mock := newRepo(t)
	dbErr := errors.New("page unavailable")
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT count\(\*\) FROM comments`).WithArgs(7).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(`SELECT .* FROM comments`).WithArgs(7, 20, 0).WillReturnError(dbErr)
	mock.ExpectRollback()
	_, _, err := repo.ListComments(t.Context(), 7, domain.Page{Limit: 20})
	require.ErrorIs(t, err, dbErr)
}

func TestUpdatePreservesOmittedTitleAndClearsDescription(t *testing.T) {
	repo, mock := newRepo(t)
	now := time.Now()
	mock.ExpectQuery(`UPDATE tasks SET title = COALESCE\(\$1, title\).* RETURNING`).
		WithArgs(nil, "", 7).
		WillReturnRows(taskRows().AddRow(7, "kept", "", "todo", now, now))
	empty := ""
	task, err := repo.Update(t.Context(), 7, nil, &empty)
	require.NoError(t, err)
	require.Equal(t, "kept", task.Title)
	require.Empty(t, task.Description)
}

func TestConditionalStatusUpdate(t *testing.T) {
	repo, mock := newRepo(t)
	const query = `UPDATE tasks SET status = \$1.*WHERE id = \$2 AND status = \$3 RETURNING .*INSERT INTO task_outbox`
	now := time.Now()
	mock.ExpectQuery(query).WithArgs("done", 7, "in_progress", "task.status_changed").
		WillReturnRows(taskRows().AddRow(7, "task", "", "done", now.Add(-time.Hour), now))
	task, err := repo.UpdateStatus(t.Context(), 7, domain.StatusInProgress, domain.StatusDone)
	require.NoError(t, err)
	require.Equal(t, domain.StatusDone, task.Status)
	require.Equal(t, now, task.UpdatedAt)

	mock.ExpectQuery(query).WithArgs("todo", 7, "in_progress", "task.status_changed").WillReturnRows(taskRows())
	_, err = repo.UpdateStatus(t.Context(), 7, domain.StatusInProgress, domain.StatusTodo)
	var conflict *domain.ConflictError
	require.ErrorAs(t, err, &conflict)
}

func TestComments(t *testing.T) {
	repo, mock := newRepo(t)
	now := time.Now()
	comment := domain.Comment{TaskID: 7, Author: "Anna", Body: "ok"}
	mock.ExpectQuery(`INSERT INTO comments`).WithArgs(7, "Anna", "ok").
		WillReturnRows(sqlmock.NewRows([]string{"id", "created_at"}).AddRow(10, now))
	require.NoError(t, repo.AddComment(t.Context(), &comment))

	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT count\(\*\) FROM comments`).WithArgs(7).
		WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	mock.ExpectQuery(`FROM comments WHERE task_id = \$1 .*LIMIT \$2 OFFSET \$3`).WithArgs(7, 20, 0).
		WillReturnRows(sqlmock.NewRows([]string{"id", "task_id", "author", "body", "created_at"}).
			AddRow(10, 7, "Anna", "ok", now)).RowsWillBeClosed()
	mock.ExpectCommit()
	comments, total, err := repo.ListComments(t.Context(), 7, domain.Page{Limit: 20})
	require.NoError(t, err)
	require.Equal(t, 1, total)
	require.Equal(t, []domain.Comment{comment}, comments)

	mock.ExpectExec(`DELETE FROM comments WHERE id = \$1`).WithArgs(10).WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, repo.DeleteComment(t.Context(), 10))
}

func TestMissingRowsAndDatabaseErrors(t *testing.T) {
	repo, mock := newRepo(t)
	mock.ExpectQuery(`SELECT .* FROM tasks`).WithArgs(42).WillReturnRows(taskRows())
	_, err := repo.GetByID(t.Context(), 42)
	require.Equal(t, &domain.NotFoundError{Resource: "task", ID: 42}, err)

	mock.ExpectExec(`DELETE FROM tasks WHERE id = \$1`).WithArgs(42).WillReturnResult(sqlmock.NewResult(0, 0))
	require.Equal(t, &domain.NotFoundError{Resource: "task", ID: 42}, repo.Delete(t.Context(), 42))

	mock.ExpectQuery(`INSERT INTO comments`).WithArgs(42, "Anna", "ok").
		WillReturnError(&pgconn.PgError{Code: "23503"})
	err = repo.AddComment(t.Context(), &domain.Comment{TaskID: 42, Author: "Anna", Body: "ok"})
	require.Equal(t, &domain.NotFoundError{Resource: "task", ID: 42}, err)

	dbErr := errors.New("db down")
	mock.ExpectQuery(`SELECT .* FROM tasks`).WithArgs(42).WillReturnError(dbErr)
	_, err = repo.GetByID(t.Context(), 42)
	require.ErrorIs(t, err, dbErr)
	mock.ExpectExec(`DELETE FROM comments`).WithArgs(5).WillReturnError(dbErr)
	require.ErrorIs(t, repo.DeleteComment(t.Context(), 5), dbErr)
}
