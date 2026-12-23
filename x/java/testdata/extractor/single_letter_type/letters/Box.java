package letters;

public class Box<X> {
  private W<X> w = new W<>();
  public W<X> wrapped() { return w; }
}
