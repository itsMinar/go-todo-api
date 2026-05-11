package repository

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"todo-api/internal/model"
)

type TodoRepository struct {
	db *sql.DB
}

func NewTodoRepository(db *sql.DB) *TodoRepository {
	return &TodoRepository{db: db}
}

func (r *TodoRepository) Create(ctx context.Context, todo *model.Todo) error {
	query := `
		INSERT INTO todos (user_id, title, description, priority, status, due_date, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		RETURNING id, created_at, updated_at`

	now := time.Now()
	return r.db.QueryRowContext(ctx, query,
		todo.UserID, todo.Title, todo.Description,
		todo.Priority, todo.Status, todo.DueDate, now, now,
	).Scan(&todo.ID, &todo.CreatedAt, &todo.UpdatedAt)
}

func (r *TodoRepository) GetByID(ctx context.Context, id, userID int64) (*model.Todo, error) {
	query := `
		SELECT id, user_id, title, description, priority, status, due_date, created_at, updated_at
		FROM todos
		WHERE id = $1 AND user_id = $2`

	todo := &model.Todo{}
	err := r.db.QueryRowContext(ctx, query, id, userID).Scan(
		&todo.ID, &todo.UserID, &todo.Title, &todo.Description,
		&todo.Priority, &todo.Status, &todo.DueDate,
		&todo.CreatedAt, &todo.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get todo: %w", err)
	}
	return todo, nil
}

func (r *TodoRepository) List(ctx context.Context, userID int64, f model.TodoListFilter) ([]model.Todo, int, error) {
	args := []interface{}{userID}
	conds := []string{"user_id = $1"}
	n := 2

	if f.Status != nil {
		conds = append(conds, fmt.Sprintf("status = $%d", n))
		args = append(args, *f.Status)
		n++
	}
	if f.Priority != nil {
		conds = append(conds, fmt.Sprintf("priority = $%d", n))
		args = append(args, *f.Priority)
		n++
	}

	where := "WHERE " + strings.Join(conds, " AND ")

	// Count
	var total int
	err := r.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM todos "+where, args...,
	).Scan(&total)
	if err != nil {
		return nil, 0, fmt.Errorf("count todos: %w", err)
	}

	// Paginate
	offset := (f.Page - 1) * f.PageSize
	listArgs := append(args, f.PageSize, offset)
	query := fmt.Sprintf(`
		SELECT id, user_id, title, description, priority, status, due_date, created_at, updated_at
		FROM todos %s
		ORDER BY created_at DESC
		LIMIT $%d OFFSET $%d`, where, n, n+1)

	rows, err := r.db.QueryContext(ctx, query, listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list todos: %w", err)
	}
	defer rows.Close()

	var todos []model.Todo
	for rows.Next() {
		var t model.Todo
		if err := rows.Scan(
			&t.ID, &t.UserID, &t.Title, &t.Description,
			&t.Priority, &t.Status, &t.DueDate,
			&t.CreatedAt, &t.UpdatedAt,
		); err != nil {
			return nil, 0, err
		}
		todos = append(todos, t)
	}
	return todos, total, rows.Err()
}

func (r *TodoRepository) Update(ctx context.Context, todo *model.Todo) error {
	query := `
		UPDATE todos
		SET title = $1, description = $2, priority = $3, status = $4,
		    due_date = $5, updated_at = $6
		WHERE id = $7 AND user_id = $8`

	res, err := r.db.ExecContext(ctx, query,
		todo.Title, todo.Description, todo.Priority, todo.Status,
		todo.DueDate, time.Now(), todo.ID, todo.UserID,
	)
	if err != nil {
		return fmt.Errorf("update todo: %w", err)
	}
	rows, _ := res.RowsAffected()
	if rows == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (r *TodoRepository) Delete(ctx context.Context, id, userID int64) error {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM todos WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return fmt.Errorf("delete todo: %w", err)
	}
	rows, _ := res.RowsAffected()
	if rows == 0 {
		return sql.ErrNoRows
	}
	return nil
}
