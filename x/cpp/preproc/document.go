package preproc

// Document 是等长归一化的工作区：src 只读原始源码，out 可写且长度始终与 src 相同。
// 所有规则都从 src 取语义、只向 out 写入，写入统一经过 Blank/Rewrite，
// 便于集中维护「等长」不变量并为后续按 token 认领改写预留记录点。
type Document struct {
	src     []byte
	out     []byte
	claimed map[int]bool // 已被某条规则认领的 token 起始位置
}

func newDocument(src []byte) *Document {
	out := make([]byte, len(src))
	copy(out, src)
	return &Document{src: src, out: out, claimed: make(map[int]bool)}
}

// Claim 认领从 pos 开始的 token；已被认领时返回 false。
// 用于表达规则优先级：高优先级规则改写后，低优先级规则不再覆写同一 token
// （例如守卫宏改写为 if 后，独立语句宏规则不得再把整行置空）。
func (d *Document) Claim(pos int) bool {
	if d.claimed[pos] {
		return false
	}
	d.claimed[pos] = true
	return true
}

// IsClaimed 判断从 pos 开始的 token 是否已被认领。
func (d *Document) IsClaimed(pos int) bool { return d.claimed[pos] }

// Original 返回只读原始源码。
func (d *Document) Original() []byte { return d.src }

// Bytes 返回归一化结果（与原始源码等长）。
func (d *Document) Bytes() []byte { return d.out }

// Blank 把 [from,to) 置为空格（保留换行）。
func (d *Document) Blank(from, to int) {
	blankRange(d.out, from, to)
}

// Rewrite 把 [from,to) 等长改写为 text：text 超出截断，不足补空格。
func (d *Document) Rewrite(from, to int, text string) {
	blankRange(d.out, from, to)
	n := to - from
	if n > len(text) {
		n = len(text)
	}
	copy(d.out[from:from+n], text[:n])
}

// blankLineCtx 是行内规则共享的上下文：一次扫描得到 pos/eol，
// 规则只读 src、只写 out（通过 Document），并共享同一 Catalog。
type blankLineCtx struct {
	*Document
	pos int
	eol int
	cat *Catalog
}

func (c *blankLineCtx) line() []byte { return c.src[c.pos:c.eol] }

func (c *blankLineCtx) blank(from, to int) { c.Document.Blank(from, to) }
