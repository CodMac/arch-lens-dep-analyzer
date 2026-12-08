#include "nsr.h"

namespace app {

using std::set;
using std::string;

// 变量声明类型必须按 using 目标解析为外部 std::string，
// 不能命中同名的源码类型 testing::internal::string。
string g_name;

// 智能指针解包后同样按 using 目标解析内层类型：
// p->c_str() 不得命中同名的 testing::internal::string::c_str。
struct Holder {
  shared_ptr<string> p;
  void f() { p->c_str(); }
};

}  // namespace app
