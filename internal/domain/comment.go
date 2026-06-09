package domain

import "time"

type CommentID int64

type Comment struct {
	ID        CommentID
	TaskID    TaskID
	Author    string
	Body      string
	CreatedAt time.Time
}
