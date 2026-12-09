package profile

import (
	"fmt"
	"strconv"
)

// formatRow 格式化阶段行。
func formatRow(name string, wall, cpu int64, ratio, share float64) string {
	return fmt.Sprintf("%-24s %8dms %8dms %8.2f %6.1f%%\n", name, wall, cpu, ratio, share)
}

// formatSubRow 格式化子步骤行（无 CPU / 占比）。
func formatSubRow(name string, wall int64, count int) string {
	if count > 0 {
		return fmt.Sprintf("%-24s %8dms  x%d\n", name, wall, count)
	}
	return fmt.Sprintf("%-24s %8dms\n", name, wall)
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func ftoa(f float64) string { return strconv.FormatFloat(f, 'f', 2, 64) }
