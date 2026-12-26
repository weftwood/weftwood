package ratelimit_test

import (
	"context"
	"fmt"
	"time"

	"github.com/weftwood/weftwood/ratelimit"
)

func Example() {
	invites := ratelimit.Memory(2, time.Hour)
	for range 3 {
		wait, err := invites.Take(context.Background(), "user 7")
		if err != nil {
			fmt.Println(err)
		} else if wait > 0 {
			fmt.Println("too many invites, wait", wait.Round(time.Hour))
		} else {
			fmt.Println("invite sent")
		}
	}
	// Output:
	// invite sent
	// invite sent
	// too many invites, wait 1h0m0s
}
