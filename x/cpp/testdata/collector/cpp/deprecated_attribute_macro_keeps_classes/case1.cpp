#include "casablanca_attrs.h"
template<typename T> class Base {};
template<typename T> class Derived : public Base<T> { CASABLANCA_DEPRECATED("a " "b") virtual void f(); };
