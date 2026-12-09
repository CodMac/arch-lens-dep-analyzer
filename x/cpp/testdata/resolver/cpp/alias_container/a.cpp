/* 容器别名的模板实参通过 underlying 恢复，元素成员调用可解析。 */
#include <string>
#include <vector>

namespace ac {

struct Item {
  std::string content;
};

using Items = std::vector<Item>;

void use(const Items &items) {
  items[0].content.size();
}

} // namespace ac
