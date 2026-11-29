/* 完整返回类型 return_decl_type：保留声明器中的 * / & / const；return_type 仍为基类型。 */

namespace rt {

struct S {
    int v;
};

int plain();
int *ptr();
const char *cptr();
S &ref();
S &&rref();
const S &cref();

class T {
public:
    operator S &();
    operator S *();
    S &operator=(const S &o);
};

} // namespace rt
