// Command app is the composition root: it wires adapters to services and
// makes no business decisions of its own.
package main

import (
	"example.com/wiring/internal/service"
	"example.com/wiring/internal/storage"
	"example.com/wiring/internal/transport"
)

func main() {
	repo := storage.NewMemoryRepo()
	svc := service.NewOrderService(repo)
	handler := transport.NewHandler(svc)
	_ = handler
}
