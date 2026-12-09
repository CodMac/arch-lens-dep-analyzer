/* 前导 `::` 的外部类型应归一化为不带前导的 QN。 */
#include <string>

namespace gqt {

void use(::std::string s, ::std::ostream *os);

} // namespace gqt
