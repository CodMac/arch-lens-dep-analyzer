
namespace n {
struct segment {};

struct Holder {
    typedef segment segment_type;
    void f() {
        int segment = 0;
        segment_type* p = nullptr;
        (void)segment;
        (void)p;
    }
};
}
