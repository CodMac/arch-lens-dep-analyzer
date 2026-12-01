// 嵌套同名类型：字段 TYPE_ARG 必须按使用位置的作用域解析，
// 不能退化为外层/其它文件的同名类型。
namespace ta {

struct Payload {
    int outer;
};

struct Outer {
    struct Payload {
        int mid;
    };

    struct Inner {
        struct Payload {
            int deep;
        };

        Payload p;
    };
};

} // namespace ta
