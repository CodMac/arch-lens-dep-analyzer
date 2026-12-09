/* 完整返回类型 return_decl_type：保留声明器中的 * / & / const；return_type 仍为基类型。 */

namespace rt {

struct S {
    int v;
};

#define CJSON_PUBLIC(type) type

int plain();
int *ptr();
const char *cptr();
CJSON_PUBLIC(const char *) macro_cptr();
CJSON_PUBLIC(S *) macro_sptr();
S &ref();
S &&rref();
const S &cref();

class T {
public:
    operator S &();
    operator S *();
    S &operator=(const S &o);
};

// 尾置返回类型内的 decltype 逗号表达式：tree-sitter 会把逗号后的内容
// 误解析为同一声明的其余声明器，collector 只保留首个声明器。
template <typename Handler>
auto handler_test(Handler h)
  -> decltype(
    sizeof(Handler(static_cast<const Handler &>(h))),
    (static_cast<Handler &&>(h)()),
    char(0));

} // namespace rt
