package x.anno;

public class AnnotImpl implements @Marker RootI, OtherI {

  @Override
  public String hi() {
    return "impl";
  }

  @Override
  public void other() {
  }
}
