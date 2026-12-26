// CUDA 存储限定符与 kernel 启动语法，在未包含 cuda_runtime.h 时以普通源码出现。
__shared__ int g_tile[8];

__global__ void kernel(int* out)
{
    g_tile[0] = out[0];
}

__launch_bounds__(128) __global__ void kernel2(void)
{
}

void launch(int* out)
{
    kernel<<<1, 8>>>(out);
    kernel2<<<1, 1>>>();
}
