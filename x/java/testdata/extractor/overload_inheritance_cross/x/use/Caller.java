package x.use;

import x.base.Param;
import x.base.Parent;

// 只 import 顶层父类型 Param/Parent，不 import 中间父类 x.base.MidParam。
public class Caller extends Parent {

  public String take(String s) {
    return "string";
  }

  public String pick(String a, String b) {
    return "two-string";
  }

  // 与继承的 mark(Marker) 参数个数相同，但类型不兼容（Tagged 不是 String）。
  public String mark(String s) {
    return "string";
  }

  public String runTake(NameParam n) {
    return take(n);
  }

  public String runMark(Tagged t) {
    return mark(t);
  }

  public String runPick(Param p, NameParam n) {
    return pick(p, n);
  }

  public String runZero() {
    return pick();
  }

}
