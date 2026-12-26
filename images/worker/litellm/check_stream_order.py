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


async def check_order(provider, name):
    os.environ["SWITCHBACK_UPSTREAM_MODEL"] = f"{provider}/{name}"
    stream = streaming_handler.CustomStreamWrapper(
        completion_stream=iter(()), model=os.environ["SWITCHBACK_UPSTREAM_MODEL"], custom_llm_provider=provider,
        logging_obj=SimpleNamespace(model_call_details={"custom_llm_provider": provider}),
    )
    iterator = LiteLLMCompletionStreamingIterator(name, stream, "input", {}, provider)
    response = HiddenParamsAsyncIteratorWrapper(iterator)
    # Exercise the real hook and iterator shape without starting an upstream request.
    with patch.object(iterator, "__anext__", side_effect=StopAsyncIteration):
        async for _ in switchback_callback.async_post_call_streaming_iterator_hook(None, response, {}):
            raise AssertionError("unexpected response event")
    for at, text in ((20, "done-"), (10, "123")):
        with patch.object(streaming_handler, "time", SimpleNamespace(time=lambda: at)):
            part = stream.model_response_creator()
        part.choices[0].delta.content = text
        stream.chunks.append(part)
    result = litellm.stream_chunk_builder(chunks=stream.chunks, messages=[])
    if result.choices[0].message.content != "done-123":
        raise AssertionError(f"{provider} logged chunks out of order")


asyncio.run(check_order("anthropic", "kimi-for-coding"))
asyncio.run(check_order("deepseek", "deepseek-v4-pro"))
print("LiteLLM direct stream order OK")
