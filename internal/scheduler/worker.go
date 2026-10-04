package scheduler

import (
	"sync"

	"github.com/Justity/uptime-monitor/internal/checker"
	"github.com/Justity/uptime-monitor/internal/monitor"
)

func worker(jobs <-chan monitor.Monitor, results chan<- monitor.Result, wg *sync.WaitGroup) {
	defer wg.Done()

	for target := range jobs {
		result := checker.CheckTarget(target)
		results <- result
	}
}
