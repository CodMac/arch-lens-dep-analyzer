// 跨 TU 的 using 声明：本头文件被 str_api.hpp 传递包含，但 Collector 不展开
// include，因此 str_api.hpp 中的 `string` 在 binder 眼里是未解析的 `::string`。
// 调用方文件包含本头文件后，`string` 在调用点上下文可见。
#include <string>
using std::string;
