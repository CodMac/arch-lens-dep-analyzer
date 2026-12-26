namespace nc {
struct Outer {
    struct Inner {
        Inner(int v) : value(v) {}
        int value;
    };
};
struct OuterImplicit {
    struct Empty {};
};
void explicit_nested_ctor() {
    Outer::Inner(1);
}
void implicit_nested_ctor() {
    OuterImplicit::Empty();
}
namespace base {
struct Real {
    struct Endpoint {
        Endpoint(int port) : port(port) {}
        int port;
    };
};
}
void typedef_qualified_ctor() {
    typedef base::Real rp;
    rp::Endpoint(8080);
}
}
