// 裸函数式宏调用语句（展开体非空、不被归一化置空）紧跟 namespace 时，
// tree-sitter 会把整段误解析成 function_definition（宏名作返回类型、
// namespace 关键字作函数名）。`namespace` 是保留关键字，命中即应还原为命名空间。
#define LOG_CATEGORY(name) const int &name() { static const int c = 0; return c; }

LOG_CATEGORY(kHttp2)

namespace Http2
{
int value;
}

LOG_CATEGORY(kIco)

namespace
{
int anon_value;
}

namespace outer
{
LOG_CATEGORY(kInner)
namespace inner
{
int deep;
}
}
