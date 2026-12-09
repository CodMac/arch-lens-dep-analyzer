/* 模板参数 D 作为限定接收者：D 是未知类型，不应解析到其它文件的局部别名。 */
#pragma once

#include <ostream>

namespace gtest_like {

template <typename D> struct ComparisonBase {
  void DescribeTo(std::ostream *os) const { *os << D::Desc(); }
  void DescribeNegationTo(std::ostream *os) const { *os << D::NegatedDesc(); }
};

} // namespace gtest_like
