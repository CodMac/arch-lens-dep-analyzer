package im;

import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.util.List;

// 收集后期就地改写作用域的变量形态全覆盖：
// foreach / try-with-resources / catch / if 块 / switch 箭头分支（同名两分支 $N）。
// record 组件会在 desugar 中就地改写 Variable -> Field。
public class A {

    record R(int id, String name) {
    }

    void run(List<String> xs) throws IOException {
        for (String pd : xs) {
            System.out.println(pd);
        }
        try (InputStream in = new FileInputStream("x")) {
            in.read();
        } catch (IOException e) {
            e.printStackTrace();
        }
        if (xs != null) {
            String local = xs.get(0);
            System.out.println(local);
        }
        switch (xs.size()) {
            case 0 -> {
                String sw = "a";
                System.out.println(sw);
            }
            default -> {
                String sw = "b";
                System.out.println(sw);
            }
        }
    }
}
