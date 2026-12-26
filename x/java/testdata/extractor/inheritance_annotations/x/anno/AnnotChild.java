package x.anno;

// type-use 注解修饰父类型：父类型名不得被清洗成「Marker Base」。
public class AnnotChild extends @Marker Base {

  public String run() {
    return hi();
  }
}
