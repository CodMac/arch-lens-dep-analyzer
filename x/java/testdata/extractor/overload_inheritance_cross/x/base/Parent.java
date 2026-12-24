package x.base;

public class Parent {

  public String take(Param p) {
    return "param";
  }

  public String pick(Param... ps) {
    return "varargs";
  }

  public String mark(Marker m) {
    return "marker";
  }

}
