package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"todo-api/internal/model"
	"todo-api/internal/repository"
)

type TodoService struct {
	todos *repository.TodoRepository
}

func NewTodoService(todos *repository.TodoRepository) *TodoService {
	return &TodoService{todos: todos}
}

func (s *TodoService) Create(ctx context.Context, userID int64, req model.CreateTodoRequest) (*model.Todo, error) {
	if errs := validateCreateTodo(req); len(errs) > 0 {
		return nil, &ValidationError{Fields: errs}
	}

	priority := req.Priority
	if priority == "" {
		priority = model.PriorityMedium
	}

	todo := &model.Todo{
		UserID:      userID,
		Title:       strings.TrimSpace(req.Title),
		Description: strings.TrimSpace(req.Description),
		Priority:    priority,
		Status:      model.StatusPending,
		DueDate:     req.DueDate,
	}

	if err := s.todos.Create(ctx, todo); err != nil {
		return nil, fmt.Errorf("create todo: %w", err)
	}
	return todo, nil
}

func (s *TodoService) GetByID(ctx context.Context, id, userID int64) (*model.Todo, error) {
	todo, err := s.todos.GetByID(ctx, id, userID)
	if err != nil {
		return nil, fmt.Errorf("get todo: %w", err)
	}
	if todo == nil {
		return nil, ErrNotFound
	}
	return todo, nil
}

func (s *TodoService) List(ctx context.Context, userID int64, f model.TodoListFilter) (*model.PaginatedTodos, error) {
	if f.Page < 1 {
		f.Page = 1
	}
	if f.PageSize < 1 || f.PageSize > 100 {
		f.PageSize = 20
	}

	todos, total, err := s.todos.List(ctx, userID, f)
	if err != nil {
		return nil, fmt.Errorf("list todos: %w", err)
	}

	if todos == nil {
		todos = []model.Todo{}
	}

	totalPages := total / f.PageSize
	if total%f.PageSize != 0 {
		totalPages++
	}

	return &model.PaginatedTodos{
		Data:       todos,
		Total:      total,
		Page:       f.Page,
		PageSize:   f.PageSize,
		TotalPages: totalPages,
	}, nil
}

func (s *TodoService) Update(ctx context.Context, id, userID int64, req model.UpdateTodoRequest) (*model.Todo, error) {
	todo, err := s.todos.GetByID(ctx, id, userID)
	if err != nil {
		return nil, fmt.Errorf("get todo: %w", err)
	}
	if todo == nil {
		return nil, ErrNotFound
	}

	// Apply partial update
	if req.Title != nil {
		v := strings.TrimSpace(*req.Title)
		if v == "" {
			return nil, &ValidationError{Fields: map[string]string{"title": "cannot be empty"}}
		}
		todo.Title = v
	}
	if req.Description != nil {
		todo.Description = strings.TrimSpace(*req.Description)
	}
	if req.Priority != nil {
		if err := validatePriority(*req.Priority); err != nil {
			return nil, &ValidationError{Fields: map[string]string{"priority": err.Error()}}
		}
		todo.Priority = *req.Priority
	}
	if req.Status != nil {
		if err := validateStatus(*req.Status); err != nil {
			return nil, &ValidationError{Fields: map[string]string{"status": err.Error()}}
		}
		todo.Status = *req.Status
	}
	if req.DueDate != nil {
		todo.DueDate = req.DueDate
	}

	if err := s.todos.Update(ctx, todo); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("update todo: %w", err)
	}
	return todo, nil
}

func (s *TodoService) Delete(ctx context.Context, id, userID int64) error {
	err := s.todos.Delete(ctx, id, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// --- Validation ---

func validateCreateTodo(req model.CreateTodoRequest) map[string]string {
	errs := map[string]string{}
	if strings.TrimSpace(req.Title) == "" {
		errs["title"] = "required"
	} else if len(req.Title) > 255 {
		errs["title"] = "must be 255 characters or fewer"
	}
	if req.Priority != "" {
		if err := validatePriority(req.Priority); err != nil {
			errs["priority"] = err.Error()
		}
	}
	return errs
}

func validatePriority(p model.Priority) error {
	switch p {
	case model.PriorityLow, model.PriorityMedium, model.PriorityHigh:
		return nil
	}
	return fmt.Errorf("must be one of: low, medium, high")
}

func validateStatus(s model.Status) error {
	switch s {
	case model.StatusPending, model.StatusInProgress, model.StatusDone:
		return nil
	}
	return fmt.Errorf("must be one of: pending, in_progress, done")
}

var ErrNotFound = fmt.Errorf("not found")
