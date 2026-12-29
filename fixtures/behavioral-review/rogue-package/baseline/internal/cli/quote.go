// Package cli renders quotes for the terminal.
package cli

import (
	"fmt"

	"example.com/rogue/internal/service"
)

// Quote renders one discounted quote line.
func Quote(cents int64, percent int) (string, error) {
	total, err := service.Pricer{}.Total(cents, percent)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("total: %d cents", total), nil
}
