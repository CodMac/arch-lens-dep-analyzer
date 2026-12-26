#define GTEST_1_TUPLE_(T) tuple<T##0>
class GTEST_1_TUPLE_(T) {
 public:
  int f0_;
};
