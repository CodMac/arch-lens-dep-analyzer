package collector

import (
	coreast "github.com/CodMac/arch-lens-dep-analyzer/core/ast"
	"github.com/CodMac/arch-lens-dep-analyzer/x/cpp/preproc"
)

// =============================================================================
// 条件编译栈
// =============================================================================

func (c *Collector) setCondRegions(path string, regions []preproc.Region) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.condRegions[path] = regions
}

func (c *Collector) setDeadRegions(path string, regions []preproc.Region) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deadRegions[path] = regions
}

func (c *Collector) releaseCondStack(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.condRegions, path)
	delete(c.deadRegions, path)
}

// inDeadZone 判断节点是否**完全**落在 #if 0 死区内。
//
// 必须要求完全包含：tree-sitter 的错误恢复会在死区边界产出跨区 ERROR 节点
// （起点在死区内、终点在区外，可跨数百行），只看起点会把整段正常代码误判为死区。
func (c *Collector) inDeadZone(path string, node coreast.Node) bool {
	c.mu.Lock()
	regions := c.deadRegions[path]
	c.mu.Unlock()
	if len(regions) == 0 {
		return false
	}
	start, end := node.StartByte(), node.EndByte()
	for _, r := range regions {
		if start < r.Start {
			break
		}
		if start >= r.Start && end <= r.End {
			return true
		}
	}
	return false
}

// activeCondition 返回节点所在的最内层条件编译分支标签。
//
// 投影后 AST 中不再有 preproc_ifdef 节点，条件标签来自 Parser 记录的
// 「被选中分支区间」：取覆盖该节点起始字节、Depth 最大的区间。
func (c *Collector) activeCondition(path string, node coreast.Node) string {
	c.mu.Lock()
	regions := c.condRegions[path]
	c.mu.Unlock()
	if len(regions) == 0 {
		return ""
	}
	pos := node.StartByte()
	best := ""
	bestDepth := -1
	for _, r := range regions {
		if r.Start <= pos && pos < r.End && r.Depth > bestDepth {
			best, bestDepth = r.Label, r.Depth
		}
	}
	return best
}
