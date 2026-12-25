package x.widen;

// 基本类型加宽（JLS 5.1.2）是重载消解的第一阶段，优先于装箱。
public class Widen {

  String f(double x) {
    return "double";
  }

  String f(long x) {
    return "long";
  }

  String g(long x) {
    return "long";
  }

  String g(int x) {
    return "int";
  }

  String h(Object x) {
    return "object";
  }

  String h(long x) {
    return "long";
  }

  String fromInt(int v) {
    return f(v);
  }

  String nearestInt(int v) {
    return g(v);
  }

  String fromByte(byte b) {
    return g(b);
  }

  String fromChar(char c) {
    return g(c);
  }

  String wideningBeatsBoxing(int v) {
    return h(v);
  }

  String k(long x) {
    return "long";
  }

  String k(int... xs) {
    return "varargs";
  }

  // 固定元数 + 加宽（第一阶段）优先于变长参数。
  String wideningBeatsVarargs(int v) {
    return k(v);
  }
}
