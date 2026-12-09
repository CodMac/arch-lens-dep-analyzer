/* 依赖模板类型与非类型模板实参不产类型依赖。 */
#pragma once

namespace dep {

template <typename Context, int N> struct Helper {
  using parent_context_t = typename Context::template partial<N - 1>;
};

} // namespace dep
