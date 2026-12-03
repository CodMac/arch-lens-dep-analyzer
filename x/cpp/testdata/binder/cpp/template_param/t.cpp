/* 模板类型参数 Dtype 不得绑定到同名 typedef（本文件或其它文件）。 */
typedef float Dtype;

template <typename Dtype>
class Blob {
 public:
  Dtype asum_data() const;
  void scale_data(Dtype scale_factor);
  Dtype* data_;
};
