#include "kt.h"

namespace kt {

template<class Key>
typename Dict<Key>::key_type Dict<Key>::find(const key_type& key) const {
    return key;
}

template<class Key>
Dict<Key>& Dict<Key>::operator =(const Dict& o) {
    return *this;
}

} // namespace kt
