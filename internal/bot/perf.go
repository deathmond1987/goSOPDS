package bot

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

const perfSearchTimesLimit = 100

type perfMetrics struct {
	TotalSearches     int
	averageSearchTime string
	VariantsGenerated int
}

type perfCounters struct {
	mu          sync.Mutex
	metrics     perfMetrics
	searchTimes []int64
}

func newPerfCounters() *perfCounters {
	return &perfCounters{}
}

func (p *perfCounters) recordSearch(duration time.Duration, variants int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.metrics.TotalSearches++
	p.metrics.VariantsGenerated += variants
	p.searchTimes = append(p.searchTimes, duration.Milliseconds())
	if len(p.searchTimes) > perfSearchTimesLimit {
		p.searchTimes = p.searchTimes[len(p.searchTimes)-perfSearchTimesLimit:]
	}
	p.updateAverageSearchTime()
}

func (p *perfCounters) updateAverageSearchTime() {
	if len(p.searchTimes) == 0 {
		return
	}
	var sum int64
	for _, v := range p.searchTimes {
		sum += v
	}
	p.metrics.averageSearchTime = fmt.Sprintf("%.2f", float64(sum)/float64(len(p.searchTimes)))
}

func (p *perfCounters) logMetrics() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var sb strings.Builder
	sb.WriteString("=== Telegram Bot Performance Metrics ===\n")
	sb.WriteString(fmt.Sprintf("Searches: %d total, %d variants generated\n", p.metrics.TotalSearches, p.metrics.VariantsGenerated))
	sb.WriteString(fmt.Sprintf("Average Search Time: %sms\n", p.metrics.averageSearchTime))
	sb.WriteString("========================")
	return sb.String()
}

func (p *perfCounters) reset() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.metrics = perfMetrics{}
	p.searchTimes = nil
}
