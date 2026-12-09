/* Resolver 边界形态样例：函数指针 / 成员函数指针 / delete / 虚派发 / 智能指针 / auto。 */
#include <memory>

struct Svc {
    virtual int run();
    int stop();
};

struct Base {
    int value;
};

/* 函数指针调用：fp(1) 不建模为普通函数 CALL。 */
void callFuncPtr(int (*fp)(int)) {
    fp(1);
}

/* 成员函数指针调用：(s->*pm)(1) 不应产畸形外部 CALL。 */
void callMemberPtr(Svc *s, int (Svc::*pm)(void)) {
    (s->*pm)();
}

/* delete 不产关系。 */
void destroy(Svc *p) {
    delete p;
}

/* 虚派发按静态类型解析。 */
int dispatch(Svc *s) {
    return s->run();
}

/* 智能指针：p->run() 解包到内层 Svc。 */
int smartPtr() {
    std::unique_ptr<Svc> p;
    return p->run();
}

Svc makeSvc();

/* auto 推导：s = makeSvc() 的返回类型为 Svc，s.run() 归属 Svc::run。 */
int autoVar() {
    auto s = makeSvc();
    return s.run();
}

/* 结构体函数指针字段调用：h->fn(1) 同样不产 CALL（间接调用无静态目标）。 */
struct Hook {
    void (*fn)(int);
};

void callFieldPtr(Hook *h) {
    h->fn(1);
}
