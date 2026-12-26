#define ATTR __attribute__((visibility("default")))
#define PUGIXML_FUNCTION
#define MYINT int
#define emit (*this) ^
ATTR int f1();
ATTR PUGIXML_FUNCTION void f2();
bool PUGIXML_FUNCTION operator&&(bool a, bool b);
MYINT f3();
void g() { emit changed(); }
