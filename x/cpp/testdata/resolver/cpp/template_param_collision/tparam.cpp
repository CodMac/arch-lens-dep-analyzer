#include "collider.h"

#include <vector>

namespace tp {

// A 是模板形参：A::make() 的实际类型未知，不得绑定到其它文件的 `using A = Impostor`。
template <typename A>
struct Box {
    void f() {
        A::make();
    }
};

// Dtype 是多字母模板形参（非单大写字母），同样不得跨文件绑定到 collide::Dtype。
template <typename Dtype>
struct Wrap {
    void g() {
        Dtype::make();
    }
};

// 源码类型缺少成员：不得合成 `Real::nope` 幻影外部方法。
struct Real {
    int x;
};

void use_real(Real& r) {
    r.nope();
    Real::nope();
}

// 真正的外部接收者：仍应产出外部方法 std::vector::push_back（收紧不误伤）。
void use_ext(std::vector<int>& v) {
    v.push_back(1);
}

} // namespace tp
