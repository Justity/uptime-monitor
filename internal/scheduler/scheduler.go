package scheduler

import (
	"fmt"
	"sync"
	"time"

	"github.com/Justity/uptime-monitor/internal/checker"
	"github.com/Justity/uptime-monitor/internal/monitor"
)

func (s *Scheduler) Run() {
	reg := checker.NewRegistry()
	for {
		jobs := make(chan monitor.Monitor)
		results := make(chan monitor.Result)
		var wg sync.WaitGroup

		for i := 0; i < s.WorkerCount; i++ {
			wg.Add(1)
			go worker(reg, jobs, results, &wg)
		}

		go func() {
			for _, target := range s.Targets {
				jobs <- target
			}
			close(jobs)
		}()

		go func() {
			wg.Wait()
			close(results)
		}()

		for result := range results {
			fmt.Println(result)
		}

		time.Sleep(s.Interval)
	}
}
