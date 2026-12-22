package ports

type Repository interface {
	Save(name string) error
}
