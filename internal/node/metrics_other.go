//go:build !linux

package node

import (
	"os"
	"runtime"

	"github.com/alim-tg/dozor/internal/probe"
)

type collector struct{}

func newCollector() *collector { return &collector{} }

func (c *collector) Collect() *probe.Metrics {
	h, _ := os.Hostname()
	return &probe.Metrics{Hostname: h, OS: runtime.GOOS, CPUs: runtime.NumCPU()}
}
