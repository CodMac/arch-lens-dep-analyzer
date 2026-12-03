// 声明文件自身不含 using std::string;，binder 将其锚为 `::string`。
// 调用点上下文（str_caller.cpp）通过 common.hpp 的 using 可见 std::string。
#include "common.hpp"

namespace ot2 {

void k(const string& s);
void k(int n);

} // namespace ot2
