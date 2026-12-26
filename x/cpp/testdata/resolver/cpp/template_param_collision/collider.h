#pragma once

// 无关文件中的同名符号，用于诱导「模板形参被绑定到其它文件同名类型」的缺陷。
namespace collide {

struct Impostor {
    static void make();
};

struct Dtype {
    static void make();
};

using A = Impostor;

} // namespace collide
