/* 无关函数体内的局部类型别名 D，不得被其它文件的模板参数 D 命中。 */
#pragma once

namespace other {

struct UserData {
  template <typename T> void set(T &&value) {
    using D = typename T::type;
    (void)value;
    (void)sizeof(D);
  }
};

} // namespace other
