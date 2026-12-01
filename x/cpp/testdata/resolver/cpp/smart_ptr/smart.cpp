// 智能指针/optional 解包：p->run() 的接收者类型应为内层 Svc。
#include <memory>
#include <optional>

namespace sp {

struct Svc {
    void run();
    int value() const;
};

void use_smart() {
    std::unique_ptr<Svc> p;
    p->run();

    std::shared_ptr<Svc> q;
    q->run();

    std::optional<Svc> o;
    o->value();
}

} // namespace sp
