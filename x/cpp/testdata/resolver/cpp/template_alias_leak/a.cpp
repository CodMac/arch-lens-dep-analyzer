namespace tal {

template <class T, class P, class C = P> struct Iterator {
    using ParentType = P;
    using CurrentType = C;

    ParentType parent{0};
    CurrentType current{0};

    bool neq(const Iterator &other) const {
        return parent != other.parent; // 类型是模板参数 P，未知
    }

    void advance() {
        current.next_sibling(); // 类型是模板参数 C，未知
    }
};

// 同文件另一类的单字母别名，不得被 Iterator 的模板参数 P/C 命中。
struct AliasLeak {
    using P = int;
    using C = int;
};

// 显式运算符成员调用：tree-sitter 把 this->operator!= 解析成 ERROR。
struct Ops {
    int v{0};
    bool operator!=(const Ops &other) const { return v != other.v; }
    bool operator==(const Ops &other) const {
        return !this->operator!=(other);
    }
};

} // namespace tal
