#define GTEST_ADD_REF_(T) typename std::add_lvalue_reference<T>::type
#define GTEST_TUPLE_ELEMENT_(i, T) typename std::tuple_element<i, T>::type
  static GTEST_ADD_REF_(GTEST_TUPLE_ELEMENT_(0, Tuple))
  Field(Tuple& t) { return t.f0_; }
