package repository

import "database/sql"

type Repository struct {
	User    *UserRepository
	Session *SessionRepository
	Product *ProductRepository
}

// Создаёт экземпляр с переданными зависимостями
func New(db *sql.DB) *Repository {
	return &Repository{User: NewUserRepository(db), Session: &SessionRepository{db: db}, Product: &ProductRepository{db: db}}
}
