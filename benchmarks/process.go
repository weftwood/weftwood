package main

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// cpuTime is the processor time that a process has used on all cores.
func cpuTime(pid int) (time.Duration, error) {
	if runtime.GOOS == "linux" { // ps only has whole seconds there
		stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			return 0, err
		}
		return parseStat(string(stat))
	}
	return parseTime(output("ps", "-o", "time=", "-p", strconv.Itoa(pid)))
}

// parseStat adds the user and system time in /proc/<pid>/stat, which are in
// hundredths of a second.
func parseStat(stat string) (time.Duration, error) {
	_, rest, _ := strings.Cut(stat[strings.LastIndexByte(stat, ')')+1:], " ")
	fields := strings.Fields(rest)
	if len(fields) < 13 {
		return 0, fmt.Errorf("cannot read %q", stat)
	}
	user, err := strconv.Atoi(fields[11])
	if err != nil {
		return 0, err
	}
	system, err := strconv.Atoi(fields[12])
	return time.Duration(user+system) * 10 * time.Millisecond, err
}

// parseTime reads [[days-]hours:]minutes:seconds.
func parseTime(s string) (total time.Duration, err error) {
	days, clock, ok := strings.Cut(s, "-")
	if !ok {
		days, clock = "0", s
	}
	d, err := strconv.Atoi(days)
	if err != nil {
		return 0, err
	}
	for part := range strings.SplitSeq(clock, ":") {
		n, err := strconv.ParseFloat(part, 64)
		if err != nil {
			return 0, err
		}
		total = total*60 + time.Duration(n*float64(time.Second))
	}
	return total + time.Duration(d)*24*time.Hour, nil
}

// memory is what a process holds in RAM.
func memory(pid int) (int64, error) {
	kb, err := strconv.ParseInt(output("ps", "-o", "rss=", "-p", strconv.Itoa(pid)), 10, 64)
	return kb * 1024, err
}

func machine() string {
	name := "unknown processor"
	if runtime.GOOS == "darwin" {
		name = output("sysctl", "-n", "machdep.cpu.brand_string")
	} else if info, err := os.ReadFile("/proc/cpuinfo"); err == nil {
		if _, rest, ok := strings.Cut(string(info), "model name"); ok {
			line, _, _ := strings.Cut(rest, "\n")
			name = strings.TrimSpace(strings.TrimLeft(line, "\t :"))
		}
	}
	return fmt.Sprintf("%s, %d cores", name, runtime.NumCPU())
}
