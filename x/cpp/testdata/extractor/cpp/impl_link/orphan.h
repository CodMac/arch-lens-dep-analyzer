/* ImplLink 反例：声明存在但定义文件未 include 本头文件，不应跨翻译单元配对。 */
#ifndef IMPL_LINK_ORPHAN_H
#define IMPL_LINK_ORPHAN_H

namespace impl {

int orphan(int x);

} // namespace impl

#endif // IMPL_LINK_ORPHAN_H
