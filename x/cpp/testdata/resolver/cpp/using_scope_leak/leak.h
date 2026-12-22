/* 类体内 using 声明与跨文件同名别名不应污染类型解析。 */
#ifndef USING_SCOPE_LEAK_H
#define USING_SCOPE_LEAK_H

namespace net {

struct Base {
    struct Response;
    void keep();
};

struct Response : Base {
    // 引入基类嵌套类型/成员：只影响派生类作用域，不是文件级类型别名。
    using Base::Response;
    using Base::keep;
    void set_result(int code);
};

struct Request {
    void reset(int code);
};

} // namespace net

#endif
