/* using 声明与命名空间别名应产 USE 依赖。 */

namespace udns {
void ud_free();
struct UdType {
    int v;
};
}

using udns::UdType;

namespace udns2 {
struct T {};
}

using namespace udns2;

struct UdBase {
    void ud_method();
};

struct UdDerived : UdBase {
    using UdBase::ud_method;
};

namespace ud_alias = udns;

namespace udns_outer {
namespace inner {}
}

// 限定名别名：目标为源码内命名空间。
namespace q_alias = udns_outer::inner;

// 外部命名空间别名（简单名 / 限定名）不应被静默丢弃。
namespace ext_alias = extns;
namespace ext_alias2 = boost::python;
namespace abs_alias = ::boost::python;

void ud_fn() {
    using udns::ud_free;
}

// 相对非限定/限定命名空间：按当前命名空间逐级补前缀解析到源码命名空间。
namespace rel_ns {
namespace inner {}
namespace deep {
void rel_user() {
    using namespace inner;
}
}
void rel_qual_user() {
    using namespace rel_ns::inner;
}
// 前导 `::`（全局作用域）不进入 QN。
void abs_qual_user() {
    using namespace ::rel_ns::inner;
}
}
