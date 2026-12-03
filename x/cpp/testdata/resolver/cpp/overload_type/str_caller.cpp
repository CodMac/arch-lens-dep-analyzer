// 实参为 std::string，应命中 k(const string&) 而非 k(int)。
#include <string>

#include "common.hpp"
#include "str_api.hpp"

using namespace ot2;

void use_cross_tu_using(const std::string& s) {
  k(s);
}
