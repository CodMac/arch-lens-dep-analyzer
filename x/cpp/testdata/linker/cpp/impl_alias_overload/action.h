#ifndef LINKER_IMPL_ALIAS_OVERLOAD_H
#define LINKER_IMPL_ALIAS_OVERLOAD_H

namespace task {

struct delegate {};

// action / func 是不同别名，但底层类型相同，展开后的参数类型签名一致。
using action = delegate;
using func = delegate;

struct event_args {};

class factory {
public:
    void continue_with(const action& a);
    void continue_with(const func& f);
    void on_about(const event_args& e);
};

} // namespace task

#endif
