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

} // namespace se
