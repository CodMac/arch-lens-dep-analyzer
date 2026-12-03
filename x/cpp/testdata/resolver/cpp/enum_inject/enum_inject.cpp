namespace ei {

class Caffe {
 public:
  enum Brew { CPU, GPU };
  enum class Scoped { A };
  static void set_mode(Brew mode);
};

void use_enum() {
  Caffe::set_mode(Caffe::CPU);
  Caffe::set_mode(Caffe::GPU);
  (void)Caffe::Scoped::A;
}

} // namespace ei
