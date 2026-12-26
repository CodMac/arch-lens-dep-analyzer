#define GTEST_NO_INLINE_ __attribute__((noinline))
#define GTEST_NO_TAIL_CALL_ __attribute__((no_instrument_function))
GTEST_NO_INLINE_ GTEST_NO_TAIL_CALL_ std::string
GetCurrentOsStackTraceExceptTop(UnitTest* u, int skip_count) {
  return "";
}
