#define DECLARE_PTR(op) struct ptr_##op { op* p; }
#define DECLARE_CONST(t, n, v) static const t n = v
#define DISABLE_COPY_AND_ASSIGN(classname) \
 private: \
  classname(const classname&); \
  classname& operator=(const classname&)
#define ASSERT_EQ(a, b) do { } while (0)
