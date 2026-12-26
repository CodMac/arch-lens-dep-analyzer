/* 未被 leak.cpp include：其中的成员别名对 leak.cpp 不可见。 */
#ifndef USING_SCOPE_LEAK_OTHER_H
#define USING_SCOPE_LEAK_OTHER_H

namespace rpc {

template <typename Operation>
struct Skeleton {
    using Request = typename Operation::Request;
    using Response = typename Operation::Response;
};

template struct Skeleton<struct Op>;

} // namespace rpc

#endif
