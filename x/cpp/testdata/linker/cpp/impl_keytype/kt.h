/* 类模板成员的声明/定义：参数使用类内 typedef（key_type），
   定义的 WithQN 展开可能与声明不一致，但 QN 相同，应配对 ImplLink。 */
#ifndef LINKER_IMPL_KEYTYPE_H
#define LINKER_IMPL_KEYTYPE_H

namespace kt {

template<class Key>
struct Dict {
    typedef Key key_type;

    key_type find(const key_type& key) const;
    Dict& operator=(const Dict& o);
};

} // namespace kt

#endif
