#include <functional>

namespace fsh {

int f(int x);
int g(int x);

struct CallableField {
    std::function<int(int)> f;
    int run(int x) { return f(x); } // 字段 f（std::function），不是 fsh::f
};

struct MethodOwner {
    int f(int x) { return x; }
    int run(int x) { return f(x); } // 宿主类成员方法 f
};

int use_owner(MethodOwner& o, int x) { return o.run(x); }

} // namespace fsh
