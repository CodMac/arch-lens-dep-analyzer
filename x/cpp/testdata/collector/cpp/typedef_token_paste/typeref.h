#ifndef TYPEREF_H
#define TYPEREF_H

// token-paste 类型宏：别名 tb_<arg>_ref_t 在原文中并不存在，只能由宏体合成。
#define __tb_typeref__(object) \
    struct __tb_##object##_dummy_t { int dummy; } const* tb_##object##_ref_t

#endif
