package p2;

import beans.Bean;

public class BeanUser {
  public void run() {
    java.util.function.Function<Bean, String> a = Bean::getName;
    java.util.function.BiConsumer<Bean, String> b = Bean::setName;
  }
}
