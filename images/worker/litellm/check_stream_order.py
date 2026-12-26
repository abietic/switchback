"""Run via stdin in the built Worker, in /opt/switchback/litellm, without network."""
import asyncio
import os
from types import SimpleNamespace
from unittest.mock import patch

os.environ["LITELLM_LOCAL_MODEL_COST_MAP"] = "True"

import litellm
from litellm.litellm_core_utils import streaming_handler
from litellm.responses.litellm_completion_transformation.streaming_iterator import (
    LiteLLMCompletionStreamingIterator,
)
from litellm.router_utils.add_retry_fallback_headers import HiddenParamsAsyncIteratorWrapper

from switchback_callback import switchback_callback


async def check_order(provider, name, times):
    os.environ["SWITCHBACK_UPSTREAM_MODEL"] = f"{provider}/{name}"
    parts = zip(times, ("done-", "123"))

    # Feed the real Responses iterator, including the first read inside the hook.
    class LocalStream(streaming_handler.CustomStreamWrapper):
        async def __anext__(self):
            item = next(parts, None)
            if item is None:
                raise StopAsyncIteration
            at, text = item
            with patch.object(streaming_handler, "time", SimpleNamespace(time=lambda: at)):
                part = self.model_response_creator()
            part.choices[0].delta.content = text
            self.chunks.append(part)
            return part

    stream = LocalStream(
        completion_stream=iter(()), model=os.environ["SWITCHBACK_UPSTREAM_MODEL"], custom_llm_provider=provider,
        logging_obj=SimpleNamespace(model_call_details={"custom_llm_provider": provider}),
    )
    iterator = LiteLLMCompletionStreamingIterator(name, stream, "input", {}, provider)
    response = HiddenParamsAsyncIteratorWrapper(iterator)
    visible = []
    async for event in switchback_callback.async_post_call_streaming_iterator_hook(None, response, {}):
        if event.type == "response.output_text.delta":
            visible.append(event.delta)
    result = litellm.stream_chunk_builder(chunks=stream.chunks, messages=[])
    return "".join(visible), result.choices[0].message.content


async def main():
    failed = []
    for provider, name in (("anthropic", "kimi-for-coding"), ("deepseek", "deepseek-v4-pro")):
        for times in ((10, 20), (20, 10)):
            visible, logged = await check_order(provider, name, times)
            print(provider, times, "visible", repr(visible), "logged", repr(logged))
            if visible != "done-123" or logged != "done-123":
                failed.append((provider, times))
    if failed:
        raise AssertionError(f"out-of-order streams: {failed}")
    print("LiteLLM direct stream order OK")


asyncio.run(main())
