
#define CUSTOM_MACRO(x) register_thing(x)

namespace py {

template <typename T>
struct class_ {
    template <typename... Args>
    explicit class_(Args&&...) {}
};

} // namespace py

class Widget {};

struct Svc {
    void method() {}
};

void reg_chain() {
    py::class_<Widget>(nullptr).CUSTOM_MACRO(42);
}

void reg_normal(Svc& s) {
    s.method();
}
