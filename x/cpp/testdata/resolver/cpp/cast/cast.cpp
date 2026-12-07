/* Resolver 强转样例。 */
#include "cast.h"

namespace cst {

void cast_all(void *raw, CastPoly *poly) {
    CastA *c_style = (CastA *)raw;
    CastA *s_cast = static_cast<CastA *>(raw);
    CastPolyD *d_cast = dynamic_cast<CastPolyD *>(poly);
    const CastA *k_cast = const_cast<const CastA *>(c_style);
    CastB *r_cast = reinterpret_cast<CastB *>(raw);

    /* (void)x 抑制形态：不产 CAST */
    (void)c_style;
    (void)s_cast;
    (void)d_cast;
    (void)k_cast;
    (void)r_cast;
}

/* 模板参数 Dtype 遮蔽同名全局 typedef：C 风格转换不应命中 cst::Dtype。 */
template <typename Dtype>
Dtype cast_template(Dtype x) {
    return (Dtype)x + (Dtype)1.0;
}

/* 局部变量遮蔽同名类型：`(n) + x` 被 tree-sitter 误判为 C 风格转换，
   变量不是类型，不应产 CAST。 */
int cast_local_var(int x) {
    int n = x + 1;
    return x * (n) + x % (n);
}

} // namespace cst
