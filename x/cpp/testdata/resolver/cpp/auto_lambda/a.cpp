/* auto 变量从 lambda 调用推导类型；推导失败时成员调用不产 `var::method`。 */
#include <string>

namespace al {

void use() {
  auto make = []() -> std::string { return std::string(); };
  auto s = make();
  s.size();

  auto t = []() { return 1; }();
  t.foo();
}

} // namespace al
