package x.anno;

// 注解 + 泛型实参同时修饰父类型：先剥注解再剥泛型实参。
public class AnnotGeneric extends @Marker GenericBase<String> {

  public String run() {
    return hi();
  }
}
