package service

import (
	"context"
	"fmt"
	"time"

	"task-tracker/internal/domain"
)

//go:generate go tool mockgen -source=task.go -destination=mock/mock_service.go -package=mock_service

type TaskRepository interface {
	Create(ctx context.Context, t *domain.Task) error
	GetByID(ctx context.Context, id domain.TaskID) (domain.Task, error)
	List(ctx context.Context, f domain.TaskFilter) ([]domain.Task, int, error)
	Update(ctx context.Context, t *domain.Task) error
	UpdateStatus(ctx context.Context, id domain.TaskID, s domain.Status) error
	Delete(ctx context.Context, id domain.TaskID) error
	AddComment(ctx context.Context, c *domain.Comment) error
	ListComments(ctx context.Context, taskID domain.TaskID, p domain.Page) ([]domain.Comment, int, error)
	DeleteComment(ctx context.Context, id domain.CommentID) error
}

type EventPublisher interface {
	Publish(ctx context.Context, e domain.Event)
}

type TaskService struct {
	repo   TaskRepository
	events EventPublisher
}

func NewTaskService(repo TaskRepository, events EventPublisher) *TaskService {
	return &TaskService{repo: repo, events: events}
}

func (s *TaskService) Create(ctx context.Context, title, description string) (domain.Task, error) {
	t := domain.Task{Title: title, Description: description}
	if err := s.repo.Create(ctx, &t); err != nil {
		return domain.Task{}, err
	}
	s.events.Publish(ctx, domain.Event{Type: domain.EventTaskCreated, TaskID: t.ID, Status: t.Status, At: time.Now()})
	return t, nil
}

func (s *TaskService) Get(ctx context.Context, id domain.TaskID) (domain.Task, error) {
	return s.repo.GetByID(ctx, id)
}

func (s *TaskService) List(ctx context.Context, f domain.TaskFilter) ([]domain.Task, int, error) {
	return s.repo.List(ctx, f)
}

func (s *TaskService) Update(ctx context.Context, id domain.TaskID, title, description *string) (domain.Task, error) {
	t, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return domain.Task{}, err
	}
	if title != nil {
		t.Title = *title
	}
	if description != nil {
		t.Description = *description
	}
	if err := s.repo.Update(ctx, &t); err != nil {
		return domain.Task{}, err
	}
	return t, nil
}

func (s *TaskService) ChangeStatus(ctx context.Context, id domain.TaskID, next domain.Status) (domain.Task, error) {
	t, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return domain.Task{}, err
	}
	if !t.Status.CanTransitionTo(next) {
		return domain.Task{}, &domain.ConflictError{Message: fmt.Sprintf("cannot change status from %s to %s", t.Status, next)}
	}
	if err := s.repo.UpdateStatus(ctx, id, next); err != nil {
		return domain.Task{}, err
	}
	t.Status = next
	s.events.Publish(ctx, domain.Event{Type: domain.EventTaskStatusChanged, TaskID: id, Status: next, At: time.Now()})
	return t, nil
}

func (s *TaskService) Delete(ctx context.Context, id domain.TaskID) error {
	return s.repo.Delete(ctx, id)
}

func (s *TaskService) AddComment(ctx context.Context, taskID domain.TaskID, author, body string) (domain.Comment, error) {
	if _, err := s.repo.GetByID(ctx, taskID); err != nil {
		return domain.Comment{}, err
	}
	c := domain.Comment{TaskID: taskID, Author: author, Body: body}
	if err := s.repo.AddComment(ctx, &c); err != nil {
		return domain.Comment{}, err
	}
	return c, nil
}

func (s *TaskService) ListComments(ctx context.Context, taskID domain.TaskID, p domain.Page) ([]domain.Comment, int, error) {
	if _, err := s.repo.GetByID(ctx, taskID); err != nil {
		return nil, 0, err
	}
	return s.repo.ListComments(ctx, taskID, p)
}

func (s *TaskService) DeleteComment(ctx context.Context, id domain.CommentID) error {
	return s.repo.DeleteComment(ctx, id)
}
