/* 继承自前向声明的基类：通过基类定义解析 value()，不能被同名前向声明遮蔽。 */
#include "base.h"
#include "derived.h"

namespace fd {

template <typename T>
void Derived<T>::run() {
  this->value();
}

template class Derived<int>;

} // namespace fd
