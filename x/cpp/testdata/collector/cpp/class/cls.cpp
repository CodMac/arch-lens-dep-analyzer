/* 类族：访问级别、嵌套类型、friend、static/const/mutable、final、抽象类。 */

class FriendClass {
public:
    int fc;
};

class Abstract {
public:
    virtual void pure() = 0;
    virtual ~Abstract() {}
};

class FinalClass final {
public:
    int fv;
};

class Outer {
public:
    struct NestedStruct {
        int ns;
    };

    class NestedClass {
    public:
        int nc;
    };

    enum NestedEnum {
        NE_A
    };

    enum class NestedScoped {
        NS_A
    };

    typedef int nested_alias_t;

    static int static_field;
    static int* static_ptr;
    static const int static_const_field = 1;
    const int const_field = 2;
    mutable int mutable_field;

    void pub_method();

    friend void friend_func(Outer&);
    friend class FriendClass;

protected:
    int prot_field;
    void prot_method();

private:
    int priv_field;
    void priv_method();

public:
    class Inner {
    public:
        int deep;
    };
};

void friend_func(Outer& o) {
    o.priv_field = 0;
}

/* 字段初始化器是限定名时不得被当成额外声明器（幻影字段）。 */
namespace qi {
enum E { V };
}

struct QualInit {
    int a = qi::V;
};

/* 类内前向声明（无类外定义）：应保留为 Class 声明元素，供字段类型解析。 */
class FwdOnly {
public:
    class Opaque;
    Opaque* ptr;
};

/* 模板前向声明（无类外定义）：应保留为 Class 声明元素。 */
template <typename T>
class TplFwd;

/* 类外定义的嵌套类：Name 取末段，QN 保留完整限定。 */
class Outer2 {
public:
    class Deferred;
};

class Outer2::Deferred {
public:
    int dv;
};

/* 类外定义的模板嵌套类：外层模板实参须剥离，保留 ::Inner 后缀。 */
template <typename T>
class OuterTpl {
public:
    class Inner;
};

template <typename T>
class OuterTpl<T>::Inner {
public:
    int iv;
};

/* 类内 static 成员定义。 */
int Outer::static_field = 0;
int* Outer::static_ptr = 0;
