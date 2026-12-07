/* Resolver 强转样例：C 风格 + 四种显式转换关键字 + (void) 抑制。 */
#ifndef RESOLVER_CAST_H
#define RESOLVER_CAST_H

namespace cst {

struct CastA {
    int a;
};

struct CastB {
    int b;
};

struct CastPoly {
    virtual ~CastPoly() {}
};

struct CastPolyD : public CastPoly {
    int d;
};

/* 与模板参数同名的全局 typedef：模板内应被模板参数遮蔽。 */
typedef float Dtype;

} // namespace cst

#endif // RESOLVER_CAST_H
