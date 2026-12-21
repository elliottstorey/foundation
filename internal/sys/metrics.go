package sys

import (
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func ReadMetrics() HostMetrics {
	hostname, _ := os.Hostname()
	metrics := HostMetrics{Hostname: hostname}
	metrics.CPUPercent = readCPUPercent()
	metrics.MemUsedGB, metrics.MemTotalGB = readMemoryGB()
	metrics.DiskUsedGB, metrics.DiskTotalGB = readDiskGB("/")
	return metrics
}

func readCPUPercent() float64 {
	idleOne, totalOne, ok := readCPUStat()
	if !ok {
		return 0
	}
	time.Sleep(150 * time.Millisecond)
	idleTwo, totalTwo, ok := readCPUStat()
	if !ok || totalTwo <= totalOne {
		return 0
	}
	totalDelta := float64(totalTwo - totalOne)
	idleDelta := float64(idleTwo - idleOne)
	return (1.0 - idleDelta/totalDelta) * 100.0
}

func readCPUStat() (uint64, uint64, bool) {
	content, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, 0, false
	}
	firstLine, _, _ := strings.Cut(string(content), "\n")
	fields := strings.Fields(firstLine)
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, 0, false
	}
	var total uint64
	var idle uint64
	for index, field := range fields[1:] {
		value, err := strconv.ParseUint(field, 10, 64)
		if err != nil {
			continue
		}
		total += value
		if index == 3 || index == 4 {
			idle += value
		}
	}
	return idle, total, true
}

func readMemoryGB() (float64, float64) {
	content, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	var totalKB uint64
	var availableKB uint64
	for _, line := range strings.Split(string(content), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		value, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			totalKB = value
		case "MemAvailable:":
			availableKB = value
		}
	}
	const kbPerGB = 1024.0 * 1024.0
	return float64(totalKB-availableKB) / kbPerGB, float64(totalKB) / kbPerGB
}

func readDiskGB(mountPath string) (float64, float64) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(mountPath, &stat); err != nil {
		return 0, 0
	}
	const bytesPerGB = 1024.0 * 1024.0 * 1024.0
	totalBytes := float64(stat.Blocks) * float64(stat.Bsize)
	freeBytes := float64(stat.Bavail) * float64(stat.Bsize)
	return (totalBytes - freeBytes) / bytesPerGB, totalBytes / bytesPerGB
}
