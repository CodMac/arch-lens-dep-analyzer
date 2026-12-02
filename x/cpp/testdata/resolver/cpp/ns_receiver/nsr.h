// 命名空间接收者解析：源码内存在 std 命名空间（gtest 等库会这样写），
// 同时其它命名空间有同名成员 set，用于验证不退回全局短名。
namespace testing {
namespace internal {

class ThreadLocal {
 public:
  void set(const int& v);
};

// 与 std::string 同名的源码类型，用于验证限定名不退回短名。
typedef int string;

}  // namespace internal
}  // namespace testing

namespace std {

template <typename T>
class allocator;

}  // namespace std
