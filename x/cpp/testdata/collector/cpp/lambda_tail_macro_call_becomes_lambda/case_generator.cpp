#define GENERATOR(TYPE) folly::Generator<TYPE>() + [=](auto&& yield)
void drive() {
  auto gen = GENERATOR(int) {
    int inner = 1;
    (void)inner;
  };
}
void afterDrive() {}
