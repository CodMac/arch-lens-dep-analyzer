// 返回类型中被并入的非类型声明说明符（constexpr/consteval/constinit）必须被剥离。
// tree-sitter 会把「类型在前、constexpr 在后」（unsigned constexpr）整体解析成
// 单个 sized_type_specifier，constexpr 被吸收进类型节点文本；若原样进入
// return_type / return_decl_type，类型解析失败（return_type_with_qn 为空、无 RETURN）。

// 吸收进 sized_type_specifier 的形态（回归重点）。
unsigned constexpr ret_unsigned_trail(const char c) { return 0; }
long constexpr ret_long_trail() { return 0; }
unsigned long long constexpr ret_ull_trail() { return 0; }
signed constexpr ret_signed_trail() { return 0; }
short constexpr ret_short_trail() { return 0; }

// constexpr 在前：本就是独立 type_qualifier，不应受影响。
constexpr int ret_constexpr_prefix() { return 0; }
inline constexpr unsigned long ret_inline_constexpr_prefix() { return 0; }

// 存储类说明符（static/inline）本就独立，不应进入类型。
static inline int ret_static_inline() { return 0; }

// 类内方法同样适用（吸收形态）。
struct Holder {
    unsigned constexpr value() const { return 0; }
    long constexpr value_long() const { return 0; }
};
