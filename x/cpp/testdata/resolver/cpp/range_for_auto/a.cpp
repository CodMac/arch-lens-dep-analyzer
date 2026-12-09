/* range-for 的 auto 循环变量按容器元素类型推导。 */
#include <string>
#include <vector>

namespace rf {

struct Item {
  std::string content;
};

void use(const std::vector<Item> &items) {
  for (const auto &item : items) {
    item.content.size();
  }
}

} // namespace rf
