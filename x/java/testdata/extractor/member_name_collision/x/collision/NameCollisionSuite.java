package x.collision;

// 类型名与字段名分属不同命名空间：`Tick` 嵌套类 + 同名字段合法，
// 字段 QN 会被消歧为 `...Tick$2`，但引用点仍写 `Tick`。
public class NameCollisionSuite {
    class Tick {}

    final Tick Tick = new Tick();

    // 外部 JDK 静态工厂返回 ByteBuffer，用于区分 byte[] / ByteBuffer 重载。
    public Object fromBinary(byte[] bytes, String manifest) {
        return null;
    }

    public Object fromBinary(java.nio.ByteBuffer bytes, String manifest) {
        return bytes;
    }

    public Object probe(byte[] bytes, String manifest) {
        return fromBinary(java.nio.ByteBuffer.wrap(bytes), manifest);
    }

    // 全限定静态调用：必须把 `java.nio.ByteBuffer` 识别为类型接收者，
    // 不能逐段在包名上解析成 `java.wrap()`。
    public Object probeFqn(byte[] bytes) {
        return java.nio.ByteBuffer.wrap(bytes);
    }

    static class Factory {
        static Object make(byte[] bytes) {
            return bytes;
        }
    }

    // 源码内全限定静态调用：目标应为 Factory.make，而不是错拼的 `x.make()`。
    public Object probeInternalFqn(byte[] bytes) {
        return x.collision.NameCollisionSuite.Factory.make(bytes);
    }

    static class Msg {}

    static class Specific extends Msg {}

    static class Builder {
        Builder mergeFrom(Msg m) {
            return this;
        }

        // 参数类型跨行书写：声明侧类型文本必须归一化，否则方法 QN /
        // parameters_with_qn 会把换行带进去，与引用侧/重载比较全部失配。
        Builder mergeFrom(
            x.collision
                .NameCollisionSuite.Specific s) {
            return this;
        }

        // cast 类型跨行书写（protobuf 生成代码常见），必须归一化后才能命中
        // Specific 重载，而不是调用者自身 mergeFrom(Msg)。
        Builder probe(Msg m) {
            return mergeFrom(
                (x.collision
                        .NameCollisionSuite.Specific)
                    m);
        }
    }
}
