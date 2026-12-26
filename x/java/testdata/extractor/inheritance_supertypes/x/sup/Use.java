package x.sup;

public class Use {

  public void callEnum(Leaf l) {
    l.midDefault();
  }

  public void callRecord(Rec r) {
    r.rootDefault();
  }

  public void callDiamond(Diamond d) {
    d.diamond();
  }

  public void callNearest(NearSub s) {
    s.near();
  }

  // 枚举类型名静态访问 + 枚举接收者访问接口常量。
  public int enumStatic() {
    return Leaf.CONST;
  }

  public int enumReceiver(Leaf l) {
    return l.CONST;
  }
}
