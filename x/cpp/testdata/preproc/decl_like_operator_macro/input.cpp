#define BCHAIN_OPERATOR(op) _bchain<T> operator op (T) const { return *this; }
class B {
  BCHAIN_OPERATOR(<);
  int v;
};
