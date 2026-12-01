/* auto / decltype 占位符声明类型推导。 */
namespace ad {

struct Svc {
    void run() {}
    int value() const { return 0; }
};

Svc make();

void use_auto() {
    auto s = make();
    s.run();
    s.value();
}

void use_auto_new() {
    auto* p = new Svc();
    p->run();
}

} // namespace ad
