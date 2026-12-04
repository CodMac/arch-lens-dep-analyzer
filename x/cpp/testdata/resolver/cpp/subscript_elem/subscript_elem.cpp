#include <vector>

namespace se {

struct Blob {
    int cpu_data() const { return 0; }
};

struct Net {
    const std::vector<Blob*>& input_blobs() const { return blobs_; }
    std::vector<Blob*> blobs_;
};

void use_chain(Net* net) {
    net->input_blobs()[0]->cpu_data();
}

void use_var() {
    std::vector<Blob> blobs;
    blobs[0].cpu_data();
}

// 函数指针容器：下标取出函数指针后间接调用，无可静态解析的目标，不产 CALL。
typedef int (*Fn)(int);

void indirect() {
    std::vector<Fn> fns;
    fns[0](1);
}

} // namespace se
