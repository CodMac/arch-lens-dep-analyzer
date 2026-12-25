package x.infer;

import java.util.List;

public class OverloadInferenceSuite {
  interface Agent {}
  static class BaseAgent implements Agent {}

  void unboxInt(Integer value) { add(value.intValue()); }
  void add(Integer v) {}
  void add(int v) {}

  void unboxLong(Long value) { take(value.longValue()); }
  void take(Long v) {}
  void take(long v) {}

  void unboxBoolean(Boolean value) { flag(value.booleanValue()); }
  void flag(Boolean v) {}
  void flag(boolean v) {}

  void unboxDouble(Double value) { real(value.doubleValue()); }
  void real(Double v) {}
  void real(double v) {}

  void parseInt(String s) { intAdd(Integer.parseInt(s)); }
  void intAdd(Object v) {}
  void intAdd(int v) {}

  static class Composite {
    Composite(List<? extends Agent> agents) { this(agents.toArray(new Agent[0])); }
    Composite(Agent... agents) {}
  }

  static boolean sameStackTrace(Throwable a, Throwable b) { return eq(a.getStackTrace(), b.getStackTrace()); }
  static boolean eq(Throwable a, Throwable b) { return false; }
  static boolean eq(StackTraceElement[] a, StackTraceElement[] b) { return false; }

  void stringLen(String s) { intAdd(s.length()); }

  int fact(int n) { return n <= 1 ? 1 : n * fact(n - 1); }

  long rec(long n) { return n <= 0 ? 0 : rec(n - 1); }
  long rec(int n) { return n; }

  void unboxChar(Character value) { letter(value.charValue()); }
  void letter(Character v) {}
  void letter(char v) {}

  void unboxFloat(Float value) { realF(value.floatValue()); }
  void realF(Float v) {}
  void realF(float v) {}

  void objectGetClass(Object o) { klass(o.getClass()); }
  void klass(Object v) {}
  void klass(Class<?> v) {}

  void listSize(java.util.List<String> list) { intAdd(list.size()); }

  void stringTrim(String s) { text(s.trim()); }
  void text(Object v) {}
  void text(String v) {}
}
