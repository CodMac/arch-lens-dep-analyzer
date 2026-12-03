#include "base.hpp"

namespace caffe {

struct Blob {
  // string 经 base.hpp -> common.hpp 的 `using std::string;` 可见。
  string shape_string() const;
};

}  // namespace caffe
