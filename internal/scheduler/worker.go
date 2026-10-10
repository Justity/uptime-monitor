package scheduler

import (
	"context"
	"sync"

	"github.com/Justity/uptime-monitor/internal/checker"
	"github.com/Justity/uptime-monitor/internal/monitor"
)

func worker(reg *checker.Registry, jobs <-chan monitor.Monitor, results chan<- monitor.Result, wg *sync.WaitGroup) {
	defer wg.Done()

	for target := range jobs {
		results <- reg.Check(context.Background(), target)
	}
}
