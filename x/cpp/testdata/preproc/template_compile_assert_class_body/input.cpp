#define template_compile_assert(c, n) static_assert(c, #n)
class Widget {
  template_compile_assert(sizeof(int) > 0, int_must_be_positive);
  int value;
};
