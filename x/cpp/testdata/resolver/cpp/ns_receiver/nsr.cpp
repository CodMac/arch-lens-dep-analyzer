#include "nsr.h"

namespace app {

using std::set;
using std::string;

// 变量声明类型必须按 using 目标解析为外部 std::string，
// 不能命中同名的源码类型 testing::internal::string。
string g_name;

}  // namespace app
