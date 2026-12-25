// 类头尾部的对象宏：基类子句宏与尾置返回宏。
// 未展开时宏名被 tree-sitter 当成声明符而报 ERROR；等长置空宏名后恢复
// `class console final {` 与 `auto f() {`（基类/返回类型因宏不展开不建模）。
#define STATIC_ : base
#define ASYNC_ -> ret
#define INTERFACE_ : public iface

struct base {};
struct ret {};
struct iface {};
struct other {};

class console final STATIC_ {
public:
    void write_line() {}
};

auto make() ASYNC_ {
    return ret{};
}

class impl INTERFACE_, public other {
};
