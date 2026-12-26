package x.probe;

import java.io.StringReader;

public class Probe {
  int e;
  int value;

  static class Entry {
    int length() { return 1; }
    boolean ok() { return true; }
  }

  // 1. enhanced-for: loop var shadows parameter used in iterable
  int enhanced(String[] s) {
    int total = 0;
    for (String s : s) {
      total += s.length();
    }
    return total;
  }

  // 2. try-with-resources: later resource shadows outer variable used in earlier init
  int tryShadow(String r) throws Exception {
    try (StringReader a = new StringReader(r); StringReader r = new StringReader("x")) {
      return a.read() + r.read();
    }
  }

  // 3. try resource referencing previous resource (legal)
  int tryChain() throws Exception {
    try (StringReader a = new StringReader("x"); StringReader b = new StringReader(read(a))) {
      return a.read() + b.read();
    }
  }

  int read(StringReader reader) throws Exception { return reader.read(); }

  // 4. catch param shadows field
  int catchField() {
    try {
      return 1;
    } catch (RuntimeException e) {
      return e.hashCode();
    }
  }

  // 5. if pattern var shadows outer field used left of &&
  boolean ifPatternLeft(Entry entry) {
    if (e > 0 && entry instanceof Entry e && e.ok()) {
      return e.length() > 0;
    }
    return false;
  }

  // 6. while pattern
  int whilePattern(Entry entry) {
    int n = 0;
    while (entry instanceof Entry d && d.ok()) {
      n += d.length();
      break;
    }
    return n;
  }

  // 7. do-while pattern
  int doPattern(Entry entry) {
    int n = 0;
    do {
      n++;
    } while (entry instanceof Entry d && d.ok());
    return n;
  }

  // 8. for condition pattern
  int forPattern(Entry entry) {
    int n = 0;
    for (; entry instanceof Entry f && f.ok(); ) {
      n += f.length();
      break;
    }
    return n;
  }

  // 9. if pattern with non-block then and block else
  int ifMixed(Entry entry) {
    if (entry instanceof Entry g) return g.length();
    else { return 0; }
  }

  // 10. ternary pattern
  int ternary(Entry entry) {
    return entry instanceof Entry h ? h.length() : 0;
  }

  // 11. nested blocks and shadow via header
  int nestedHeader(int i) {
    int total = 0;
    for (int i2 = i; i2 > 0; i2--) {
      if (i2 > 1) {
        total += i2;
      }
    }
    return total;
  }

  // 12. method references
  static int helper(int x) { return x; }
  int inst(int x) { return x; }

  int refs(Probe other) {
    java.util.function.IntUnaryOperator a = Probe::helper;
    java.util.function.IntUnaryOperator b = this::inst;
    java.util.function.IntUnaryOperator c = other::inst;
    java.util.function.IntSupplier d = Entry::new;
    return a.applyAsInt(1) + b.applyAsInt(2) + c.applyAsInt(3);
  }

  int fieldMethodSame() {
    int size = value + e;
    return size;
  }

  int ctorArg(String r) { return new java.io.StringReader(r).read(); }

  int tryParam(String r) throws Exception {
    try (StringReader a = new StringReader(r)) {
      return a.read() + r.length();
    }
  }

  int tryParamShadowLeft(String r) throws Exception {
    try (StringReader x = new StringReader(r); StringReader r2 = new StringReader("y")) {
      return x.read() + r2.read();
    }
  }

  boolean whileLeft(Entry entry) {
    while (e > 0 && entry instanceof Entry e && e.ok()) {
      return e.length() > 0;
    }
    return false;
  }

  int forLeft(Entry entry) {
    int n = 0;
    for (; e > 0 && entry instanceof Entry e && e.ok(); ) {
      n += e.length();
      break;
    }
    return n;
  }

  int doLeft(Entry entry) {
    int n = 0;
    do {
      n++;
    } while (e > 0 && entry instanceof Entry e && e.ok());
    return n;
  }
}
