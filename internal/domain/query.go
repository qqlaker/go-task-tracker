package domain

type Page struct {
	Limit  int
	Offset int
}

type TaskFilter struct {
	Status Status
	Page   Page
}
