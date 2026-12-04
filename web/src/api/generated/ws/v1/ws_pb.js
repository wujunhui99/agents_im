/*eslint-disable block-scoped-var, id-length, no-control-regex, no-magic-numbers, no-prototype-builtins, no-redeclare, no-shadow, no-var, sort-vars*/
import * as $protobuf from "protobufjs/minimal";

// Common aliases
const $Reader = $protobuf.Reader, $Writer = $protobuf.Writer, $util = $protobuf.util;

// Exported root namespace
const $root = $protobuf.roots["default"] || ($protobuf.roots["default"] = {});

export const ws = $root.ws = (() => {

    /**
     * Namespace ws.
     * @exports ws
     * @namespace
     */
    const ws = {};

    ws.v1 = (function() {

        /**
         * Namespace v1.
         * @memberof ws
         * @namespace
         */
        const v1 = {};

        v1.ClientFrame = (function() {

            /**
             * Properties of a ClientFrame.
             * @memberof ws.v1
             * @interface IClientFrame
             * @property {string|null} [requestId] ClientFrame requestId
             * @property {string|null} [traceId] ClientFrame traceId
             * @property {ws.v1.IHeartbeat|null} [heartbeat] ClientFrame heartbeat
             * @property {ws.v1.ISendMessageCommand|null} [sendMessage] ClientFrame sendMessage
             * @property {ws.v1.IPullMessagesCommand|null} [pullMessages] ClientFrame pullMessages
             * @property {ws.v1.IGetConversationSeqsCommand|null} [getConversationSeqs] ClientFrame getConversationSeqs
             * @property {ws.v1.IMarkConversationReadCommand|null} [markConversationRead] ClientFrame markConversationRead
             * @property {ws.v1.IRawCommand|null} [raw] ClientFrame raw
             */

            /**
             * Constructs a new ClientFrame.
             * @memberof ws.v1
             * @classdesc Represents a ClientFrame.
             * @implements IClientFrame
             * @constructor
             * @param {ws.v1.IClientFrame=} [properties] Properties to set
             */
            function ClientFrame(properties) {
                if (properties)
                    for (let keys = Object.keys(properties), i = 0; i < keys.length; ++i)
                        if (properties[keys[i]] != null && keys[i] !== "__proto__")
                            this[keys[i]] = properties[keys[i]];
            }

            /**
             * ClientFrame requestId.
             * @member {string} requestId
             * @memberof ws.v1.ClientFrame
             * @instance
             */
            ClientFrame.prototype.requestId = "";

            /**
             * ClientFrame traceId.
             * @member {string} traceId
             * @memberof ws.v1.ClientFrame
             * @instance
             */
            ClientFrame.prototype.traceId = "";

            /**
             * ClientFrame heartbeat.
             * @member {ws.v1.IHeartbeat|null|undefined} heartbeat
             * @memberof ws.v1.ClientFrame
             * @instance
             */
            ClientFrame.prototype.heartbeat = null;

            /**
             * ClientFrame sendMessage.
             * @member {ws.v1.ISendMessageCommand|null|undefined} sendMessage
             * @memberof ws.v1.ClientFrame
             * @instance
             */
            ClientFrame.prototype.sendMessage = null;

            /**
             * ClientFrame pullMessages.
             * @member {ws.v1.IPullMessagesCommand|null|undefined} pullMessages
             * @memberof ws.v1.ClientFrame
             * @instance
             */
            ClientFrame.prototype.pullMessages = null;

            /**
             * ClientFrame getConversationSeqs.
             * @member {ws.v1.IGetConversationSeqsCommand|null|undefined} getConversationSeqs
             * @memberof ws.v1.ClientFrame
             * @instance
             */
            ClientFrame.prototype.getConversationSeqs = null;

            /**
             * ClientFrame markConversationRead.
             * @member {ws.v1.IMarkConversationReadCommand|null|undefined} markConversationRead
             * @memberof ws.v1.ClientFrame
             * @instance
             */
            ClientFrame.prototype.markConversationRead = null;

            /**
             * ClientFrame raw.
             * @member {ws.v1.IRawCommand|null|undefined} raw
             * @memberof ws.v1.ClientFrame
             * @instance
             */
            ClientFrame.prototype.raw = null;

            // OneOf field names bound to virtual getters and setters
            let $oneOfFields;

            /**
             * ClientFrame command.
             * @member {"heartbeat"|"sendMessage"|"pullMessages"|"getConversationSeqs"|"markConversationRead"|"raw"|undefined} command
             * @memberof ws.v1.ClientFrame
             * @instance
             */
            Object.defineProperty(ClientFrame.prototype, "command", {
                get: $util.oneOfGetter($oneOfFields = ["heartbeat", "sendMessage", "pullMessages", "getConversationSeqs", "markConversationRead", "raw"]),
                set: $util.oneOfSetter($oneOfFields)
            });

            /**
             * Creates a new ClientFrame instance using the specified properties.
             * @function create
             * @memberof ws.v1.ClientFrame
             * @static
             * @param {ws.v1.IClientFrame=} [properties] Properties to set
             * @returns {ws.v1.ClientFrame} ClientFrame instance
             */
            ClientFrame.create = function create(properties) {
                return new ClientFrame(properties);
            };

            /**
             * Encodes the specified ClientFrame message. Does not implicitly {@link ws.v1.ClientFrame.verify|verify} messages.
             * @function encode
             * @memberof ws.v1.ClientFrame
             * @static
             * @param {ws.v1.IClientFrame} message ClientFrame message or plain object to encode
             * @param {$protobuf.Writer} [writer] Writer to encode to
             * @returns {$protobuf.Writer} Writer
             */
            ClientFrame.encode = function encode(message, writer, q) {
                if (!writer)
                    writer = $Writer.create();
                if (q === undefined)
                    q = 0;
                if (q > $util.recursionLimit)
                    throw Error("max depth exceeded");
                if (message.requestId != null && Object.hasOwnProperty.call(message, "requestId"))
                    writer.uint32(/* id 1, wireType 2 =*/10).string(message.requestId);
                if (message.traceId != null && Object.hasOwnProperty.call(message, "traceId"))
                    writer.uint32(/* id 2, wireType 2 =*/18).string(message.traceId);
                if (message.heartbeat != null && Object.hasOwnProperty.call(message, "heartbeat"))
                    $root.ws.v1.Heartbeat.encode(message.heartbeat, writer.uint32(/* id 3, wireType 2 =*/26).fork(), q + 1).ldelim();
                if (message.sendMessage != null && Object.hasOwnProperty.call(message, "sendMessage"))
                    $root.ws.v1.SendMessageCommand.encode(message.sendMessage, writer.uint32(/* id 4, wireType 2 =*/34).fork(), q + 1).ldelim();
                if (message.pullMessages != null && Object.hasOwnProperty.call(message, "pullMessages"))
                    $root.ws.v1.PullMessagesCommand.encode(message.pullMessages, writer.uint32(/* id 5, wireType 2 =*/42).fork(), q + 1).ldelim();
                if (message.getConversationSeqs != null && Object.hasOwnProperty.call(message, "getConversationSeqs"))
                    $root.ws.v1.GetConversationSeqsCommand.encode(message.getConversationSeqs, writer.uint32(/* id 6, wireType 2 =*/50).fork(), q + 1).ldelim();
                if (message.markConversationRead != null && Object.hasOwnProperty.call(message, "markConversationRead"))
                    $root.ws.v1.MarkConversationReadCommand.encode(message.markConversationRead, writer.uint32(/* id 7, wireType 2 =*/58).fork(), q + 1).ldelim();
                if (message.raw != null && Object.hasOwnProperty.call(message, "raw"))
                    $root.ws.v1.RawCommand.encode(message.raw, writer.uint32(/* id 15, wireType 2 =*/122).fork(), q + 1).ldelim();
                return writer;
            };

            /**
             * Decodes a ClientFrame message from the specified reader or buffer.
             * @function decode
             * @memberof ws.v1.ClientFrame
             * @static
             * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
             * @param {number} [length] Message length if known beforehand
             * @returns {ws.v1.ClientFrame} ClientFrame
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            ClientFrame.decode = function decode(reader, length, error, long) {
                if (!(reader instanceof $Reader))
                    reader = $Reader.create(reader);
                if (long === undefined)
                    long = 0;
                if (long > $Reader.recursionLimit)
                    throw Error("maximum nesting depth exceeded");
                let end, message;
                if (length === undefined)
                    end = reader.len;
                else {
                    end = reader.pos + length;
                    if (end > reader.len)
                        throw RangeError("index out of range");
                    length = reader.len;
                    reader.len = end;
                }
                message = new $root.ws.v1.ClientFrame();
                while (reader.pos < end) {
                    let tag = reader.uint32();
                    if (tag === error)
                        break;
                    switch (tag >>> 3) {
                    case 1: {
                            message.requestId = reader.string();
                            break;
                        }
                    case 2: {
                            message.traceId = reader.string();
                            break;
                        }
                    case 3: {
                            message.heartbeat = $root.ws.v1.Heartbeat.decode(reader, reader.uint32(), undefined, long + 1);
                            break;
                        }
                    case 4: {
                            message.sendMessage = $root.ws.v1.SendMessageCommand.decode(reader, reader.uint32(), undefined, long + 1);
                            break;
                        }
                    case 5: {
                            message.pullMessages = $root.ws.v1.PullMessagesCommand.decode(reader, reader.uint32(), undefined, long + 1);
                            break;
                        }
                    case 6: {
                            message.getConversationSeqs = $root.ws.v1.GetConversationSeqsCommand.decode(reader, reader.uint32(), undefined, long + 1);
                            break;
                        }
                    case 7: {
                            message.markConversationRead = $root.ws.v1.MarkConversationReadCommand.decode(reader, reader.uint32(), undefined, long + 1);
                            break;
                        }
                    case 15: {
                            message.raw = $root.ws.v1.RawCommand.decode(reader, reader.uint32(), undefined, long + 1);
                            break;
                        }
                    default:
                        reader.skipType(tag & 7, long);
                        break;
                    }
                }
                if (length !== undefined) {
                    if (reader.pos !== end)
                        throw RangeError("index out of range");
                    reader.len = length;
                }
                return message;
            };

            /**
             * Gets the default type url for ClientFrame
             * @function getTypeUrl
             * @memberof ws.v1.ClientFrame
             * @static
             * @param {string} [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns {string} The default type url
             */
            ClientFrame.getTypeUrl = function getTypeUrl(typeUrlPrefix) {
                if (typeUrlPrefix === undefined) {
                    typeUrlPrefix = "type.googleapis.com";
                }
                return typeUrlPrefix + "/ws.v1.ClientFrame";
            };

            return ClientFrame;
        })();

        v1.Heartbeat = (function() {

            /**
             * Properties of a Heartbeat.
             * @memberof ws.v1
             * @interface IHeartbeat
             */

            /**
             * Constructs a new Heartbeat.
             * @memberof ws.v1
             * @classdesc Represents a Heartbeat.
             * @implements IHeartbeat
             * @constructor
             * @param {ws.v1.IHeartbeat=} [properties] Properties to set
             */
            function Heartbeat(properties) {
                if (properties)
                    for (let keys = Object.keys(properties), i = 0; i < keys.length; ++i)
                        if (properties[keys[i]] != null && keys[i] !== "__proto__")
                            this[keys[i]] = properties[keys[i]];
            }

            /**
             * Creates a new Heartbeat instance using the specified properties.
             * @function create
             * @memberof ws.v1.Heartbeat
             * @static
             * @param {ws.v1.IHeartbeat=} [properties] Properties to set
             * @returns {ws.v1.Heartbeat} Heartbeat instance
             */
            Heartbeat.create = function create(properties) {
                return new Heartbeat(properties);
            };

            /**
             * Encodes the specified Heartbeat message. Does not implicitly {@link ws.v1.Heartbeat.verify|verify} messages.
             * @function encode
             * @memberof ws.v1.Heartbeat
             * @static
             * @param {ws.v1.IHeartbeat} message Heartbeat message or plain object to encode
             * @param {$protobuf.Writer} [writer] Writer to encode to
             * @returns {$protobuf.Writer} Writer
             */
            Heartbeat.encode = function encode(message, writer, q) {
                if (!writer)
                    writer = $Writer.create();
                if (q === undefined)
                    q = 0;
                if (q > $util.recursionLimit)
                    throw Error("max depth exceeded");
                return writer;
            };

            /**
             * Decodes a Heartbeat message from the specified reader or buffer.
             * @function decode
             * @memberof ws.v1.Heartbeat
             * @static
             * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
             * @param {number} [length] Message length if known beforehand
             * @returns {ws.v1.Heartbeat} Heartbeat
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            Heartbeat.decode = function decode(reader, length, error, long) {
                if (!(reader instanceof $Reader))
                    reader = $Reader.create(reader);
                if (long === undefined)
                    long = 0;
                if (long > $Reader.recursionLimit)
                    throw Error("maximum nesting depth exceeded");
                let end, message;
                if (length === undefined)
                    end = reader.len;
                else {
                    end = reader.pos + length;
                    if (end > reader.len)
                        throw RangeError("index out of range");
                    length = reader.len;
                    reader.len = end;
                }
                message = new $root.ws.v1.Heartbeat();
                while (reader.pos < end) {
                    let tag = reader.uint32();
                    if (tag === error)
                        break;
                    switch (tag >>> 3) {
                    default:
                        reader.skipType(tag & 7, long);
                        break;
                    }
                }
                if (length !== undefined) {
                    if (reader.pos !== end)
                        throw RangeError("index out of range");
                    reader.len = length;
                }
                return message;
            };

            /**
             * Gets the default type url for Heartbeat
             * @function getTypeUrl
             * @memberof ws.v1.Heartbeat
             * @static
             * @param {string} [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns {string} The default type url
             */
            Heartbeat.getTypeUrl = function getTypeUrl(typeUrlPrefix) {
                if (typeUrlPrefix === undefined) {
                    typeUrlPrefix = "type.googleapis.com";
                }
                return typeUrlPrefix + "/ws.v1.Heartbeat";
            };

            return Heartbeat;
        })();

        v1.SendMessageCommand = (function() {

            /**
             * Properties of a SendMessageCommand.
             * @memberof ws.v1
             * @interface ISendMessageCommand
             * @property {string|null} [chatType] SendMessageCommand chatType
             * @property {string|null} [receiverId] SendMessageCommand receiverId
             * @property {string|null} [groupId] SendMessageCommand groupId
             * @property {string|null} [clientMsgId] SendMessageCommand clientMsgId
             * @property {string|null} [contentType] SendMessageCommand contentType
             * @property {string|null} [content] SendMessageCommand content
             */

            /**
             * Constructs a new SendMessageCommand.
             * @memberof ws.v1
             * @classdesc Represents a SendMessageCommand.
             * @implements ISendMessageCommand
             * @constructor
             * @param {ws.v1.ISendMessageCommand=} [properties] Properties to set
             */
            function SendMessageCommand(properties) {
                if (properties)
                    for (let keys = Object.keys(properties), i = 0; i < keys.length; ++i)
                        if (properties[keys[i]] != null && keys[i] !== "__proto__")
                            this[keys[i]] = properties[keys[i]];
            }

            /**
             * SendMessageCommand chatType.
             * @member {string} chatType
             * @memberof ws.v1.SendMessageCommand
             * @instance
             */
            SendMessageCommand.prototype.chatType = "";

            /**
             * SendMessageCommand receiverId.
             * @member {string} receiverId
             * @memberof ws.v1.SendMessageCommand
             * @instance
             */
            SendMessageCommand.prototype.receiverId = "";

            /**
             * SendMessageCommand groupId.
             * @member {string} groupId
             * @memberof ws.v1.SendMessageCommand
             * @instance
             */
            SendMessageCommand.prototype.groupId = "";

            /**
             * SendMessageCommand clientMsgId.
             * @member {string} clientMsgId
             * @memberof ws.v1.SendMessageCommand
             * @instance
             */
            SendMessageCommand.prototype.clientMsgId = "";

            /**
             * SendMessageCommand contentType.
             * @member {string} contentType
             * @memberof ws.v1.SendMessageCommand
             * @instance
             */
            SendMessageCommand.prototype.contentType = "";

            /**
             * SendMessageCommand content.
             * @member {string} content
             * @memberof ws.v1.SendMessageCommand
             * @instance
             */
            SendMessageCommand.prototype.content = "";

            /**
             * Creates a new SendMessageCommand instance using the specified properties.
             * @function create
             * @memberof ws.v1.SendMessageCommand
             * @static
             * @param {ws.v1.ISendMessageCommand=} [properties] Properties to set
             * @returns {ws.v1.SendMessageCommand} SendMessageCommand instance
             */
            SendMessageCommand.create = function create(properties) {
                return new SendMessageCommand(properties);
            };

            /**
             * Encodes the specified SendMessageCommand message. Does not implicitly {@link ws.v1.SendMessageCommand.verify|verify} messages.
             * @function encode
             * @memberof ws.v1.SendMessageCommand
             * @static
             * @param {ws.v1.ISendMessageCommand} message SendMessageCommand message or plain object to encode
             * @param {$protobuf.Writer} [writer] Writer to encode to
             * @returns {$protobuf.Writer} Writer
             */
            SendMessageCommand.encode = function encode(message, writer, q) {
                if (!writer)
                    writer = $Writer.create();
                if (q === undefined)
                    q = 0;
                if (q > $util.recursionLimit)
                    throw Error("max depth exceeded");
                if (message.chatType != null && Object.hasOwnProperty.call(message, "chatType"))
                    writer.uint32(/* id 1, wireType 2 =*/10).string(message.chatType);
                if (message.receiverId != null && Object.hasOwnProperty.call(message, "receiverId"))
                    writer.uint32(/* id 2, wireType 2 =*/18).string(message.receiverId);
                if (message.groupId != null && Object.hasOwnProperty.call(message, "groupId"))
                    writer.uint32(/* id 3, wireType 2 =*/26).string(message.groupId);
                if (message.clientMsgId != null && Object.hasOwnProperty.call(message, "clientMsgId"))
                    writer.uint32(/* id 4, wireType 2 =*/34).string(message.clientMsgId);
                if (message.contentType != null && Object.hasOwnProperty.call(message, "contentType"))
                    writer.uint32(/* id 5, wireType 2 =*/42).string(message.contentType);
                if (message.content != null && Object.hasOwnProperty.call(message, "content"))
                    writer.uint32(/* id 6, wireType 2 =*/50).string(message.content);
                return writer;
            };

            /**
             * Decodes a SendMessageCommand message from the specified reader or buffer.
             * @function decode
             * @memberof ws.v1.SendMessageCommand
             * @static
             * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
             * @param {number} [length] Message length if known beforehand
             * @returns {ws.v1.SendMessageCommand} SendMessageCommand
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            SendMessageCommand.decode = function decode(reader, length, error, long) {
                if (!(reader instanceof $Reader))
                    reader = $Reader.create(reader);
                if (long === undefined)
                    long = 0;
                if (long > $Reader.recursionLimit)
                    throw Error("maximum nesting depth exceeded");
                let end, message;
                if (length === undefined)
                    end = reader.len;
                else {
                    end = reader.pos + length;
                    if (end > reader.len)
                        throw RangeError("index out of range");
                    length = reader.len;
                    reader.len = end;
                }
                message = new $root.ws.v1.SendMessageCommand();
                while (reader.pos < end) {
                    let tag = reader.uint32();
                    if (tag === error)
                        break;
                    switch (tag >>> 3) {
                    case 1: {
                            message.chatType = reader.string();
                            break;
                        }
                    case 2: {
                            message.receiverId = reader.string();
                            break;
                        }
                    case 3: {
                            message.groupId = reader.string();
                            break;
                        }
                    case 4: {
                            message.clientMsgId = reader.string();
                            break;
                        }
                    case 5: {
                            message.contentType = reader.string();
                            break;
                        }
                    case 6: {
                            message.content = reader.string();
                            break;
                        }
                    default:
                        reader.skipType(tag & 7, long);
                        break;
                    }
                }
                if (length !== undefined) {
                    if (reader.pos !== end)
                        throw RangeError("index out of range");
                    reader.len = length;
                }
                return message;
            };

            /**
             * Gets the default type url for SendMessageCommand
             * @function getTypeUrl
             * @memberof ws.v1.SendMessageCommand
             * @static
             * @param {string} [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns {string} The default type url
             */
            SendMessageCommand.getTypeUrl = function getTypeUrl(typeUrlPrefix) {
                if (typeUrlPrefix === undefined) {
                    typeUrlPrefix = "type.googleapis.com";
                }
                return typeUrlPrefix + "/ws.v1.SendMessageCommand";
            };

            return SendMessageCommand;
        })();

        v1.PullMessagesCommand = (function() {

            /**
             * Properties of a PullMessagesCommand.
             * @memberof ws.v1
             * @interface IPullMessagesCommand
             * @property {string|null} [conversationId] PullMessagesCommand conversationId
             * @property {number|null} [fromSeq] PullMessagesCommand fromSeq
             * @property {number|null} [toSeq] PullMessagesCommand toSeq
             * @property {number|null} [limit] PullMessagesCommand limit
             * @property {string|null} [order] PullMessagesCommand order
             */

            /**
             * Constructs a new PullMessagesCommand.
             * @memberof ws.v1
             * @classdesc Represents a PullMessagesCommand.
             * @implements IPullMessagesCommand
             * @constructor
             * @param {ws.v1.IPullMessagesCommand=} [properties] Properties to set
             */
            function PullMessagesCommand(properties) {
                if (properties)
                    for (let keys = Object.keys(properties), i = 0; i < keys.length; ++i)
                        if (properties[keys[i]] != null && keys[i] !== "__proto__")
                            this[keys[i]] = properties[keys[i]];
            }

            /**
             * PullMessagesCommand conversationId.
             * @member {string} conversationId
             * @memberof ws.v1.PullMessagesCommand
             * @instance
             */
            PullMessagesCommand.prototype.conversationId = "";

            /**
             * PullMessagesCommand fromSeq.
             * @member {number} fromSeq
             * @memberof ws.v1.PullMessagesCommand
             * @instance
             */
            PullMessagesCommand.prototype.fromSeq = $util.Long ? $util.Long.fromBits(0,0,false) : 0;

            /**
             * PullMessagesCommand toSeq.
             * @member {number} toSeq
             * @memberof ws.v1.PullMessagesCommand
             * @instance
             */
            PullMessagesCommand.prototype.toSeq = $util.Long ? $util.Long.fromBits(0,0,false) : 0;

            /**
             * PullMessagesCommand limit.
             * @member {number} limit
             * @memberof ws.v1.PullMessagesCommand
             * @instance
             */
            PullMessagesCommand.prototype.limit = 0;

            /**
             * PullMessagesCommand order.
             * @member {string} order
             * @memberof ws.v1.PullMessagesCommand
             * @instance
             */
            PullMessagesCommand.prototype.order = "";

            /**
             * Creates a new PullMessagesCommand instance using the specified properties.
             * @function create
             * @memberof ws.v1.PullMessagesCommand
             * @static
             * @param {ws.v1.IPullMessagesCommand=} [properties] Properties to set
             * @returns {ws.v1.PullMessagesCommand} PullMessagesCommand instance
             */
            PullMessagesCommand.create = function create(properties) {
                return new PullMessagesCommand(properties);
            };

            /**
             * Encodes the specified PullMessagesCommand message. Does not implicitly {@link ws.v1.PullMessagesCommand.verify|verify} messages.
             * @function encode
             * @memberof ws.v1.PullMessagesCommand
             * @static
             * @param {ws.v1.IPullMessagesCommand} message PullMessagesCommand message or plain object to encode
             * @param {$protobuf.Writer} [writer] Writer to encode to
             * @returns {$protobuf.Writer} Writer
             */
            PullMessagesCommand.encode = function encode(message, writer, q) {
                if (!writer)
                    writer = $Writer.create();
                if (q === undefined)
                    q = 0;
                if (q > $util.recursionLimit)
                    throw Error("max depth exceeded");
                if (message.conversationId != null && Object.hasOwnProperty.call(message, "conversationId"))
                    writer.uint32(/* id 1, wireType 2 =*/10).string(message.conversationId);
                if (message.fromSeq != null && Object.hasOwnProperty.call(message, "fromSeq"))
                    writer.uint32(/* id 2, wireType 0 =*/16).int64(message.fromSeq);
                if (message.toSeq != null && Object.hasOwnProperty.call(message, "toSeq"))
                    writer.uint32(/* id 3, wireType 0 =*/24).int64(message.toSeq);
                if (message.limit != null && Object.hasOwnProperty.call(message, "limit"))
                    writer.uint32(/* id 4, wireType 0 =*/32).int32(message.limit);
                if (message.order != null && Object.hasOwnProperty.call(message, "order"))
                    writer.uint32(/* id 5, wireType 2 =*/42).string(message.order);
                return writer;
            };

            /**
             * Decodes a PullMessagesCommand message from the specified reader or buffer.
             * @function decode
             * @memberof ws.v1.PullMessagesCommand
             * @static
             * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
             * @param {number} [length] Message length if known beforehand
             * @returns {ws.v1.PullMessagesCommand} PullMessagesCommand
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            PullMessagesCommand.decode = function decode(reader, length, error, long) {
                if (!(reader instanceof $Reader))
                    reader = $Reader.create(reader);
                if (long === undefined)
                    long = 0;
                if (long > $Reader.recursionLimit)
                    throw Error("maximum nesting depth exceeded");
                let end, message;
                if (length === undefined)
                    end = reader.len;
                else {
                    end = reader.pos + length;
                    if (end > reader.len)
                        throw RangeError("index out of range");
                    length = reader.len;
                    reader.len = end;
                }
                message = new $root.ws.v1.PullMessagesCommand();
                while (reader.pos < end) {
                    let tag = reader.uint32();
                    if (tag === error)
                        break;
                    switch (tag >>> 3) {
                    case 1: {
                            message.conversationId = reader.string();
                            break;
                        }
                    case 2: {
                            message.fromSeq = reader.int64();
                            break;
                        }
                    case 3: {
                            message.toSeq = reader.int64();
                            break;
                        }
                    case 4: {
                            message.limit = reader.int32();
                            break;
                        }
                    case 5: {
                            message.order = reader.string();
                            break;
                        }
                    default:
                        reader.skipType(tag & 7, long);
                        break;
                    }
                }
                if (length !== undefined) {
                    if (reader.pos !== end)
                        throw RangeError("index out of range");
                    reader.len = length;
                }
                return message;
            };

            /**
             * Gets the default type url for PullMessagesCommand
             * @function getTypeUrl
             * @memberof ws.v1.PullMessagesCommand
             * @static
             * @param {string} [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns {string} The default type url
             */
            PullMessagesCommand.getTypeUrl = function getTypeUrl(typeUrlPrefix) {
                if (typeUrlPrefix === undefined) {
                    typeUrlPrefix = "type.googleapis.com";
                }
                return typeUrlPrefix + "/ws.v1.PullMessagesCommand";
            };

            return PullMessagesCommand;
        })();

        v1.GetConversationSeqsCommand = (function() {

            /**
             * Properties of a GetConversationSeqsCommand.
             * @memberof ws.v1
             * @interface IGetConversationSeqsCommand
             * @property {Array.<string>|null} [conversationIds] GetConversationSeqsCommand conversationIds
             */

            /**
             * Constructs a new GetConversationSeqsCommand.
             * @memberof ws.v1
             * @classdesc Represents a GetConversationSeqsCommand.
             * @implements IGetConversationSeqsCommand
             * @constructor
             * @param {ws.v1.IGetConversationSeqsCommand=} [properties] Properties to set
             */
            function GetConversationSeqsCommand(properties) {
                this.conversationIds = [];
                if (properties)
                    for (let keys = Object.keys(properties), i = 0; i < keys.length; ++i)
                        if (properties[keys[i]] != null && keys[i] !== "__proto__")
                            this[keys[i]] = properties[keys[i]];
            }

            /**
             * GetConversationSeqsCommand conversationIds.
             * @member {Array.<string>} conversationIds
             * @memberof ws.v1.GetConversationSeqsCommand
             * @instance
             */
            GetConversationSeqsCommand.prototype.conversationIds = $util.emptyArray;

            /**
             * Creates a new GetConversationSeqsCommand instance using the specified properties.
             * @function create
             * @memberof ws.v1.GetConversationSeqsCommand
             * @static
             * @param {ws.v1.IGetConversationSeqsCommand=} [properties] Properties to set
             * @returns {ws.v1.GetConversationSeqsCommand} GetConversationSeqsCommand instance
             */
            GetConversationSeqsCommand.create = function create(properties) {
                return new GetConversationSeqsCommand(properties);
            };

            /**
             * Encodes the specified GetConversationSeqsCommand message. Does not implicitly {@link ws.v1.GetConversationSeqsCommand.verify|verify} messages.
             * @function encode
             * @memberof ws.v1.GetConversationSeqsCommand
             * @static
             * @param {ws.v1.IGetConversationSeqsCommand} message GetConversationSeqsCommand message or plain object to encode
             * @param {$protobuf.Writer} [writer] Writer to encode to
             * @returns {$protobuf.Writer} Writer
             */
            GetConversationSeqsCommand.encode = function encode(message, writer, q) {
                if (!writer)
                    writer = $Writer.create();
                if (q === undefined)
                    q = 0;
                if (q > $util.recursionLimit)
                    throw Error("max depth exceeded");
                if (message.conversationIds != null && message.conversationIds.length)
                    for (let i = 0; i < message.conversationIds.length; ++i)
                        writer.uint32(/* id 1, wireType 2 =*/10).string(message.conversationIds[i]);
                return writer;
            };

            /**
             * Decodes a GetConversationSeqsCommand message from the specified reader or buffer.
             * @function decode
             * @memberof ws.v1.GetConversationSeqsCommand
             * @static
             * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
             * @param {number} [length] Message length if known beforehand
             * @returns {ws.v1.GetConversationSeqsCommand} GetConversationSeqsCommand
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            GetConversationSeqsCommand.decode = function decode(reader, length, error, long) {
                if (!(reader instanceof $Reader))
                    reader = $Reader.create(reader);
                if (long === undefined)
                    long = 0;
                if (long > $Reader.recursionLimit)
                    throw Error("maximum nesting depth exceeded");
                let end, message;
                if (length === undefined)
                    end = reader.len;
                else {
                    end = reader.pos + length;
                    if (end > reader.len)
                        throw RangeError("index out of range");
                    length = reader.len;
                    reader.len = end;
                }
                message = new $root.ws.v1.GetConversationSeqsCommand();
                while (reader.pos < end) {
                    let tag = reader.uint32();
                    if (tag === error)
                        break;
                    switch (tag >>> 3) {
                    case 1: {
                            if (!(message.conversationIds && message.conversationIds.length))
                                message.conversationIds = [];
                            message.conversationIds.push(reader.string());
                            break;
                        }
                    default:
                        reader.skipType(tag & 7, long);
                        break;
                    }
                }
                if (length !== undefined) {
                    if (reader.pos !== end)
                        throw RangeError("index out of range");
                    reader.len = length;
                }
                return message;
            };

            /**
             * Gets the default type url for GetConversationSeqsCommand
             * @function getTypeUrl
             * @memberof ws.v1.GetConversationSeqsCommand
             * @static
             * @param {string} [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns {string} The default type url
             */
            GetConversationSeqsCommand.getTypeUrl = function getTypeUrl(typeUrlPrefix) {
                if (typeUrlPrefix === undefined) {
                    typeUrlPrefix = "type.googleapis.com";
                }
                return typeUrlPrefix + "/ws.v1.GetConversationSeqsCommand";
            };

            return GetConversationSeqsCommand;
        })();

        v1.MarkConversationReadCommand = (function() {

            /**
             * Properties of a MarkConversationReadCommand.
             * @memberof ws.v1
             * @interface IMarkConversationReadCommand
             * @property {string|null} [conversationId] MarkConversationReadCommand conversationId
             * @property {number|null} [hasReadSeq] MarkConversationReadCommand hasReadSeq
             */

            /**
             * Constructs a new MarkConversationReadCommand.
             * @memberof ws.v1
             * @classdesc Represents a MarkConversationReadCommand.
             * @implements IMarkConversationReadCommand
             * @constructor
             * @param {ws.v1.IMarkConversationReadCommand=} [properties] Properties to set
             */
            function MarkConversationReadCommand(properties) {
                if (properties)
                    for (let keys = Object.keys(properties), i = 0; i < keys.length; ++i)
                        if (properties[keys[i]] != null && keys[i] !== "__proto__")
                            this[keys[i]] = properties[keys[i]];
            }

            /**
             * MarkConversationReadCommand conversationId.
             * @member {string} conversationId
             * @memberof ws.v1.MarkConversationReadCommand
             * @instance
             */
            MarkConversationReadCommand.prototype.conversationId = "";

            /**
             * MarkConversationReadCommand hasReadSeq.
             * @member {number} hasReadSeq
             * @memberof ws.v1.MarkConversationReadCommand
             * @instance
             */
            MarkConversationReadCommand.prototype.hasReadSeq = $util.Long ? $util.Long.fromBits(0,0,false) : 0;

            /**
             * Creates a new MarkConversationReadCommand instance using the specified properties.
             * @function create
             * @memberof ws.v1.MarkConversationReadCommand
             * @static
             * @param {ws.v1.IMarkConversationReadCommand=} [properties] Properties to set
             * @returns {ws.v1.MarkConversationReadCommand} MarkConversationReadCommand instance
             */
            MarkConversationReadCommand.create = function create(properties) {
                return new MarkConversationReadCommand(properties);
            };

            /**
             * Encodes the specified MarkConversationReadCommand message. Does not implicitly {@link ws.v1.MarkConversationReadCommand.verify|verify} messages.
             * @function encode
             * @memberof ws.v1.MarkConversationReadCommand
             * @static
             * @param {ws.v1.IMarkConversationReadCommand} message MarkConversationReadCommand message or plain object to encode
             * @param {$protobuf.Writer} [writer] Writer to encode to
             * @returns {$protobuf.Writer} Writer
             */
            MarkConversationReadCommand.encode = function encode(message, writer, q) {
                if (!writer)
                    writer = $Writer.create();
                if (q === undefined)
                    q = 0;
                if (q > $util.recursionLimit)
                    throw Error("max depth exceeded");
                if (message.conversationId != null && Object.hasOwnProperty.call(message, "conversationId"))
                    writer.uint32(/* id 1, wireType 2 =*/10).string(message.conversationId);
                if (message.hasReadSeq != null && Object.hasOwnProperty.call(message, "hasReadSeq"))
                    writer.uint32(/* id 2, wireType 0 =*/16).int64(message.hasReadSeq);
                return writer;
            };

            /**
             * Decodes a MarkConversationReadCommand message from the specified reader or buffer.
             * @function decode
             * @memberof ws.v1.MarkConversationReadCommand
             * @static
             * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
             * @param {number} [length] Message length if known beforehand
             * @returns {ws.v1.MarkConversationReadCommand} MarkConversationReadCommand
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            MarkConversationReadCommand.decode = function decode(reader, length, error, long) {
                if (!(reader instanceof $Reader))
                    reader = $Reader.create(reader);
                if (long === undefined)
                    long = 0;
                if (long > $Reader.recursionLimit)
                    throw Error("maximum nesting depth exceeded");
                let end, message;
                if (length === undefined)
                    end = reader.len;
                else {
                    end = reader.pos + length;
                    if (end > reader.len)
                        throw RangeError("index out of range");
                    length = reader.len;
                    reader.len = end;
                }
                message = new $root.ws.v1.MarkConversationReadCommand();
                while (reader.pos < end) {
                    let tag = reader.uint32();
                    if (tag === error)
                        break;
                    switch (tag >>> 3) {
                    case 1: {
                            message.conversationId = reader.string();
                            break;
                        }
                    case 2: {
                            message.hasReadSeq = reader.int64();
                            break;
                        }
                    default:
                        reader.skipType(tag & 7, long);
                        break;
                    }
                }
                if (length !== undefined) {
                    if (reader.pos !== end)
                        throw RangeError("index out of range");
                    reader.len = length;
                }
                return message;
            };

            /**
             * Gets the default type url for MarkConversationReadCommand
             * @function getTypeUrl
             * @memberof ws.v1.MarkConversationReadCommand
             * @static
             * @param {string} [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns {string} The default type url
             */
            MarkConversationReadCommand.getTypeUrl = function getTypeUrl(typeUrlPrefix) {
                if (typeUrlPrefix === undefined) {
                    typeUrlPrefix = "type.googleapis.com";
                }
                return typeUrlPrefix + "/ws.v1.MarkConversationReadCommand";
            };

            return MarkConversationReadCommand;
        })();

        v1.RawCommand = (function() {

            /**
             * Properties of a RawCommand.
             * @memberof ws.v1
             * @interface IRawCommand
             * @property {string|null} [command] RawCommand command
             * @property {string|null} [payloadJson] RawCommand payloadJson
             */

            /**
             * Constructs a new RawCommand.
             * @memberof ws.v1
             * @classdesc Represents a RawCommand.
             * @implements IRawCommand
             * @constructor
             * @param {ws.v1.IRawCommand=} [properties] Properties to set
             */
            function RawCommand(properties) {
                if (properties)
                    for (let keys = Object.keys(properties), i = 0; i < keys.length; ++i)
                        if (properties[keys[i]] != null && keys[i] !== "__proto__")
                            this[keys[i]] = properties[keys[i]];
            }

            /**
             * RawCommand command.
             * @member {string} command
             * @memberof ws.v1.RawCommand
             * @instance
             */
            RawCommand.prototype.command = "";

            /**
             * RawCommand payloadJson.
             * @member {string} payloadJson
             * @memberof ws.v1.RawCommand
             * @instance
             */
            RawCommand.prototype.payloadJson = "";

            /**
             * Creates a new RawCommand instance using the specified properties.
             * @function create
             * @memberof ws.v1.RawCommand
             * @static
             * @param {ws.v1.IRawCommand=} [properties] Properties to set
             * @returns {ws.v1.RawCommand} RawCommand instance
             */
            RawCommand.create = function create(properties) {
                return new RawCommand(properties);
            };

            /**
             * Encodes the specified RawCommand message. Does not implicitly {@link ws.v1.RawCommand.verify|verify} messages.
             * @function encode
             * @memberof ws.v1.RawCommand
             * @static
             * @param {ws.v1.IRawCommand} message RawCommand message or plain object to encode
             * @param {$protobuf.Writer} [writer] Writer to encode to
             * @returns {$protobuf.Writer} Writer
             */
            RawCommand.encode = function encode(message, writer, q) {
                if (!writer)
                    writer = $Writer.create();
                if (q === undefined)
                    q = 0;
                if (q > $util.recursionLimit)
                    throw Error("max depth exceeded");
                if (message.command != null && Object.hasOwnProperty.call(message, "command"))
                    writer.uint32(/* id 1, wireType 2 =*/10).string(message.command);
                if (message.payloadJson != null && Object.hasOwnProperty.call(message, "payloadJson"))
                    writer.uint32(/* id 2, wireType 2 =*/18).string(message.payloadJson);
                return writer;
            };

            /**
             * Decodes a RawCommand message from the specified reader or buffer.
             * @function decode
             * @memberof ws.v1.RawCommand
             * @static
             * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
             * @param {number} [length] Message length if known beforehand
             * @returns {ws.v1.RawCommand} RawCommand
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            RawCommand.decode = function decode(reader, length, error, long) {
                if (!(reader instanceof $Reader))
                    reader = $Reader.create(reader);
                if (long === undefined)
                    long = 0;
                if (long > $Reader.recursionLimit)
                    throw Error("maximum nesting depth exceeded");
                let end, message;
                if (length === undefined)
                    end = reader.len;
                else {
                    end = reader.pos + length;
                    if (end > reader.len)
                        throw RangeError("index out of range");
                    length = reader.len;
                    reader.len = end;
                }
                message = new $root.ws.v1.RawCommand();
                while (reader.pos < end) {
                    let tag = reader.uint32();
                    if (tag === error)
                        break;
                    switch (tag >>> 3) {
                    case 1: {
                            message.command = reader.string();
                            break;
                        }
                    case 2: {
                            message.payloadJson = reader.string();
                            break;
                        }
                    default:
                        reader.skipType(tag & 7, long);
                        break;
                    }
                }
                if (length !== undefined) {
                    if (reader.pos !== end)
                        throw RangeError("index out of range");
                    reader.len = length;
                }
                return message;
            };

            /**
             * Gets the default type url for RawCommand
             * @function getTypeUrl
             * @memberof ws.v1.RawCommand
             * @static
             * @param {string} [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns {string} The default type url
             */
            RawCommand.getTypeUrl = function getTypeUrl(typeUrlPrefix) {
                if (typeUrlPrefix === undefined) {
                    typeUrlPrefix = "type.googleapis.com";
                }
                return typeUrlPrefix + "/ws.v1.RawCommand";
            };

            return RawCommand;
        })();

        v1.ServerFrame = (function() {

            /**
             * Properties of a ServerFrame.
             * @memberof ws.v1
             * @interface IServerFrame
             * @property {Array.<ws.v1.IServerEvent>|null} [events] ServerFrame events
             */

            /**
             * Constructs a new ServerFrame.
             * @memberof ws.v1
             * @classdesc Represents a ServerFrame.
             * @implements IServerFrame
             * @constructor
             * @param {ws.v1.IServerFrame=} [properties] Properties to set
             */
            function ServerFrame(properties) {
                this.events = [];
                if (properties)
                    for (let keys = Object.keys(properties), i = 0; i < keys.length; ++i)
                        if (properties[keys[i]] != null && keys[i] !== "__proto__")
                            this[keys[i]] = properties[keys[i]];
            }

            /**
             * ServerFrame events.
             * @member {Array.<ws.v1.IServerEvent>} events
             * @memberof ws.v1.ServerFrame
             * @instance
             */
            ServerFrame.prototype.events = $util.emptyArray;

            /**
             * Creates a new ServerFrame instance using the specified properties.
             * @function create
             * @memberof ws.v1.ServerFrame
             * @static
             * @param {ws.v1.IServerFrame=} [properties] Properties to set
             * @returns {ws.v1.ServerFrame} ServerFrame instance
             */
            ServerFrame.create = function create(properties) {
                return new ServerFrame(properties);
            };

            /**
             * Encodes the specified ServerFrame message. Does not implicitly {@link ws.v1.ServerFrame.verify|verify} messages.
             * @function encode
             * @memberof ws.v1.ServerFrame
             * @static
             * @param {ws.v1.IServerFrame} message ServerFrame message or plain object to encode
             * @param {$protobuf.Writer} [writer] Writer to encode to
             * @returns {$protobuf.Writer} Writer
             */
            ServerFrame.encode = function encode(message, writer, q) {
                if (!writer)
                    writer = $Writer.create();
                if (q === undefined)
                    q = 0;
                if (q > $util.recursionLimit)
                    throw Error("max depth exceeded");
                if (message.events != null && message.events.length)
                    for (let i = 0; i < message.events.length; ++i)
                        $root.ws.v1.ServerEvent.encode(message.events[i], writer.uint32(/* id 1, wireType 2 =*/10).fork(), q + 1).ldelim();
                return writer;
            };

            /**
             * Decodes a ServerFrame message from the specified reader or buffer.
             * @function decode
             * @memberof ws.v1.ServerFrame
             * @static
             * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
             * @param {number} [length] Message length if known beforehand
             * @returns {ws.v1.ServerFrame} ServerFrame
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            ServerFrame.decode = function decode(reader, length, error, long) {
                if (!(reader instanceof $Reader))
                    reader = $Reader.create(reader);
                if (long === undefined)
                    long = 0;
                if (long > $Reader.recursionLimit)
                    throw Error("maximum nesting depth exceeded");
                let end, message;
                if (length === undefined)
                    end = reader.len;
                else {
                    end = reader.pos + length;
                    if (end > reader.len)
                        throw RangeError("index out of range");
                    length = reader.len;
                    reader.len = end;
                }
                message = new $root.ws.v1.ServerFrame();
                while (reader.pos < end) {
                    let tag = reader.uint32();
                    if (tag === error)
                        break;
                    switch (tag >>> 3) {
                    case 1: {
                            if (!(message.events && message.events.length))
                                message.events = [];
                            message.events.push($root.ws.v1.ServerEvent.decode(reader, reader.uint32(), undefined, long + 1));
                            break;
                        }
                    default:
                        reader.skipType(tag & 7, long);
                        break;
                    }
                }
                if (length !== undefined) {
                    if (reader.pos !== end)
                        throw RangeError("index out of range");
                    reader.len = length;
                }
                return message;
            };

            /**
             * Gets the default type url for ServerFrame
             * @function getTypeUrl
             * @memberof ws.v1.ServerFrame
             * @static
             * @param {string} [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns {string} The default type url
             */
            ServerFrame.getTypeUrl = function getTypeUrl(typeUrlPrefix) {
                if (typeUrlPrefix === undefined) {
                    typeUrlPrefix = "type.googleapis.com";
                }
                return typeUrlPrefix + "/ws.v1.ServerFrame";
            };

            return ServerFrame;
        })();

        v1.ServerEvent = (function() {

            /**
             * Properties of a ServerEvent.
             * @memberof ws.v1
             * @interface IServerEvent
             * @property {ws.v1.IMessage|null} [messageReceived] ServerEvent messageReceived
             * @property {ws.v1.IMessage|null} [messageDelivered] ServerEvent messageDelivered
             * @property {ws.v1.IHeartbeatAck|null} [heartbeatAck] ServerEvent heartbeatAck
             * @property {ws.v1.ICommandAck|null} [commandAck] ServerEvent commandAck
             * @property {ws.v1.IErrorEvent|null} [error] ServerEvent error
             * @property {ws.v1.IRawEvent|null} [raw] ServerEvent raw
             */

            /**
             * Constructs a new ServerEvent.
             * @memberof ws.v1
             * @classdesc Represents a ServerEvent.
             * @implements IServerEvent
             * @constructor
             * @param {ws.v1.IServerEvent=} [properties] Properties to set
             */
            function ServerEvent(properties) {
                if (properties)
                    for (let keys = Object.keys(properties), i = 0; i < keys.length; ++i)
                        if (properties[keys[i]] != null && keys[i] !== "__proto__")
                            this[keys[i]] = properties[keys[i]];
            }

            /**
             * ServerEvent messageReceived.
             * @member {ws.v1.IMessage|null|undefined} messageReceived
             * @memberof ws.v1.ServerEvent
             * @instance
             */
            ServerEvent.prototype.messageReceived = null;

            /**
             * ServerEvent messageDelivered.
             * @member {ws.v1.IMessage|null|undefined} messageDelivered
             * @memberof ws.v1.ServerEvent
             * @instance
             */
            ServerEvent.prototype.messageDelivered = null;

            /**
             * ServerEvent heartbeatAck.
             * @member {ws.v1.IHeartbeatAck|null|undefined} heartbeatAck
             * @memberof ws.v1.ServerEvent
             * @instance
             */
            ServerEvent.prototype.heartbeatAck = null;

            /**
             * ServerEvent commandAck.
             * @member {ws.v1.ICommandAck|null|undefined} commandAck
             * @memberof ws.v1.ServerEvent
             * @instance
             */
            ServerEvent.prototype.commandAck = null;

            /**
             * ServerEvent error.
             * @member {ws.v1.IErrorEvent|null|undefined} error
             * @memberof ws.v1.ServerEvent
             * @instance
             */
            ServerEvent.prototype.error = null;

            /**
             * ServerEvent raw.
             * @member {ws.v1.IRawEvent|null|undefined} raw
             * @memberof ws.v1.ServerEvent
             * @instance
             */
            ServerEvent.prototype.raw = null;

            // OneOf field names bound to virtual getters and setters
            let $oneOfFields;

            /**
             * ServerEvent event.
             * @member {"messageReceived"|"messageDelivered"|"heartbeatAck"|"commandAck"|"error"|"raw"|undefined} event
             * @memberof ws.v1.ServerEvent
             * @instance
             */
            Object.defineProperty(ServerEvent.prototype, "event", {
                get: $util.oneOfGetter($oneOfFields = ["messageReceived", "messageDelivered", "heartbeatAck", "commandAck", "error", "raw"]),
                set: $util.oneOfSetter($oneOfFields)
            });

            /**
             * Creates a new ServerEvent instance using the specified properties.
             * @function create
             * @memberof ws.v1.ServerEvent
             * @static
             * @param {ws.v1.IServerEvent=} [properties] Properties to set
             * @returns {ws.v1.ServerEvent} ServerEvent instance
             */
            ServerEvent.create = function create(properties) {
                return new ServerEvent(properties);
            };

            /**
             * Encodes the specified ServerEvent message. Does not implicitly {@link ws.v1.ServerEvent.verify|verify} messages.
             * @function encode
             * @memberof ws.v1.ServerEvent
             * @static
             * @param {ws.v1.IServerEvent} message ServerEvent message or plain object to encode
             * @param {$protobuf.Writer} [writer] Writer to encode to
             * @returns {$protobuf.Writer} Writer
             */
            ServerEvent.encode = function encode(message, writer, q) {
                if (!writer)
                    writer = $Writer.create();
                if (q === undefined)
                    q = 0;
                if (q > $util.recursionLimit)
                    throw Error("max depth exceeded");
                if (message.messageReceived != null && Object.hasOwnProperty.call(message, "messageReceived"))
                    $root.ws.v1.Message.encode(message.messageReceived, writer.uint32(/* id 1, wireType 2 =*/10).fork(), q + 1).ldelim();
                if (message.messageDelivered != null && Object.hasOwnProperty.call(message, "messageDelivered"))
                    $root.ws.v1.Message.encode(message.messageDelivered, writer.uint32(/* id 2, wireType 2 =*/18).fork(), q + 1).ldelim();
                if (message.heartbeatAck != null && Object.hasOwnProperty.call(message, "heartbeatAck"))
                    $root.ws.v1.HeartbeatAck.encode(message.heartbeatAck, writer.uint32(/* id 3, wireType 2 =*/26).fork(), q + 1).ldelim();
                if (message.commandAck != null && Object.hasOwnProperty.call(message, "commandAck"))
                    $root.ws.v1.CommandAck.encode(message.commandAck, writer.uint32(/* id 4, wireType 2 =*/34).fork(), q + 1).ldelim();
                if (message.error != null && Object.hasOwnProperty.call(message, "error"))
                    $root.ws.v1.ErrorEvent.encode(message.error, writer.uint32(/* id 5, wireType 2 =*/42).fork(), q + 1).ldelim();
                if (message.raw != null && Object.hasOwnProperty.call(message, "raw"))
                    $root.ws.v1.RawEvent.encode(message.raw, writer.uint32(/* id 6, wireType 2 =*/50).fork(), q + 1).ldelim();
                return writer;
            };

            /**
             * Decodes a ServerEvent message from the specified reader or buffer.
             * @function decode
             * @memberof ws.v1.ServerEvent
             * @static
             * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
             * @param {number} [length] Message length if known beforehand
             * @returns {ws.v1.ServerEvent} ServerEvent
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            ServerEvent.decode = function decode(reader, length, error, long) {
                if (!(reader instanceof $Reader))
                    reader = $Reader.create(reader);
                if (long === undefined)
                    long = 0;
                if (long > $Reader.recursionLimit)
                    throw Error("maximum nesting depth exceeded");
                let end, message;
                if (length === undefined)
                    end = reader.len;
                else {
                    end = reader.pos + length;
                    if (end > reader.len)
                        throw RangeError("index out of range");
                    length = reader.len;
                    reader.len = end;
                }
                message = new $root.ws.v1.ServerEvent();
                while (reader.pos < end) {
                    let tag = reader.uint32();
                    if (tag === error)
                        break;
                    switch (tag >>> 3) {
                    case 1: {
                            message.messageReceived = $root.ws.v1.Message.decode(reader, reader.uint32(), undefined, long + 1);
                            break;
                        }
                    case 2: {
                            message.messageDelivered = $root.ws.v1.Message.decode(reader, reader.uint32(), undefined, long + 1);
                            break;
                        }
                    case 3: {
                            message.heartbeatAck = $root.ws.v1.HeartbeatAck.decode(reader, reader.uint32(), undefined, long + 1);
                            break;
                        }
                    case 4: {
                            message.commandAck = $root.ws.v1.CommandAck.decode(reader, reader.uint32(), undefined, long + 1);
                            break;
                        }
                    case 5: {
                            message.error = $root.ws.v1.ErrorEvent.decode(reader, reader.uint32(), undefined, long + 1);
                            break;
                        }
                    case 6: {
                            message.raw = $root.ws.v1.RawEvent.decode(reader, reader.uint32(), undefined, long + 1);
                            break;
                        }
                    default:
                        reader.skipType(tag & 7, long);
                        break;
                    }
                }
                if (length !== undefined) {
                    if (reader.pos !== end)
                        throw RangeError("index out of range");
                    reader.len = length;
                }
                return message;
            };

            /**
             * Gets the default type url for ServerEvent
             * @function getTypeUrl
             * @memberof ws.v1.ServerEvent
             * @static
             * @param {string} [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns {string} The default type url
             */
            ServerEvent.getTypeUrl = function getTypeUrl(typeUrlPrefix) {
                if (typeUrlPrefix === undefined) {
                    typeUrlPrefix = "type.googleapis.com";
                }
                return typeUrlPrefix + "/ws.v1.ServerEvent";
            };

            return ServerEvent;
        })();

        v1.Message = (function() {

            /**
             * Properties of a Message.
             * @memberof ws.v1
             * @interface IMessage
             * @property {string|null} [serverMsgId] Message serverMsgId
             * @property {string|null} [clientMsgId] Message clientMsgId
             * @property {string|null} [conversationId] Message conversationId
             * @property {number|null} [seq] Message seq
             * @property {string|null} [senderId] Message senderId
             * @property {string|null} [receiverId] Message receiverId
             * @property {string|null} [groupId] Message groupId
             * @property {string|null} [chatType] Message chatType
             * @property {string|null} [contentType] Message contentType
             * @property {string|null} [content] Message content
             * @property {string|null} [contentMetadataJson] Message contentMetadataJson
             * @property {string|null} [messageOrigin] Message messageOrigin
             * @property {string|null} [agentAccountId] Message agentAccountId
             * @property {string|null} [triggerServerMsgId] Message triggerServerMsgId
             * @property {string|null} [agentRunId] Message agentRunId
             * @property {boolean|null} [allowRecursiveTrigger] Message allowRecursiveTrigger
             * @property {number|null} [sendTime] Message sendTime
             * @property {number|null} [createdAt] Message createdAt
             * @property {string|null} [traceId] Message traceId
             * @property {string|null} [requestId] Message requestId
             * @property {string|null} [traceparent] Message traceparent
             * @property {string|null} [tracestate] Message tracestate
             */

            /**
             * Constructs a new Message.
             * @memberof ws.v1
             * @classdesc Represents a Message.
             * @implements IMessage
             * @constructor
             * @param {ws.v1.IMessage=} [properties] Properties to set
             */
            function Message(properties) {
                if (properties)
                    for (let keys = Object.keys(properties), i = 0; i < keys.length; ++i)
                        if (properties[keys[i]] != null && keys[i] !== "__proto__")
                            this[keys[i]] = properties[keys[i]];
            }

            /**
             * Message serverMsgId.
             * @member {string} serverMsgId
             * @memberof ws.v1.Message
             * @instance
             */
            Message.prototype.serverMsgId = "";

            /**
             * Message clientMsgId.
             * @member {string} clientMsgId
             * @memberof ws.v1.Message
             * @instance
             */
            Message.prototype.clientMsgId = "";

            /**
             * Message conversationId.
             * @member {string} conversationId
             * @memberof ws.v1.Message
             * @instance
             */
            Message.prototype.conversationId = "";

            /**
             * Message seq.
             * @member {number} seq
             * @memberof ws.v1.Message
             * @instance
             */
            Message.prototype.seq = $util.Long ? $util.Long.fromBits(0,0,false) : 0;

            /**
             * Message senderId.
             * @member {string} senderId
             * @memberof ws.v1.Message
             * @instance
             */
            Message.prototype.senderId = "";

            /**
             * Message receiverId.
             * @member {string} receiverId
             * @memberof ws.v1.Message
             * @instance
             */
            Message.prototype.receiverId = "";

            /**
             * Message groupId.
             * @member {string} groupId
             * @memberof ws.v1.Message
             * @instance
             */
            Message.prototype.groupId = "";

            /**
             * Message chatType.
             * @member {string} chatType
             * @memberof ws.v1.Message
             * @instance
             */
            Message.prototype.chatType = "";

            /**
             * Message contentType.
             * @member {string} contentType
             * @memberof ws.v1.Message
             * @instance
             */
            Message.prototype.contentType = "";

            /**
             * Message content.
             * @member {string} content
             * @memberof ws.v1.Message
             * @instance
             */
            Message.prototype.content = "";

            /**
             * Message contentMetadataJson.
             * @member {string} contentMetadataJson
             * @memberof ws.v1.Message
             * @instance
             */
            Message.prototype.contentMetadataJson = "";

            /**
             * Message messageOrigin.
             * @member {string} messageOrigin
             * @memberof ws.v1.Message
             * @instance
             */
            Message.prototype.messageOrigin = "";

            /**
             * Message agentAccountId.
             * @member {string} agentAccountId
             * @memberof ws.v1.Message
             * @instance
             */
            Message.prototype.agentAccountId = "";

            /**
             * Message triggerServerMsgId.
             * @member {string} triggerServerMsgId
             * @memberof ws.v1.Message
             * @instance
             */
            Message.prototype.triggerServerMsgId = "";

            /**
             * Message agentRunId.
             * @member {string} agentRunId
             * @memberof ws.v1.Message
             * @instance
             */
            Message.prototype.agentRunId = "";

            /**
             * Message allowRecursiveTrigger.
             * @member {boolean} allowRecursiveTrigger
             * @memberof ws.v1.Message
             * @instance
             */
            Message.prototype.allowRecursiveTrigger = false;

            /**
             * Message sendTime.
             * @member {number} sendTime
             * @memberof ws.v1.Message
             * @instance
             */
            Message.prototype.sendTime = $util.Long ? $util.Long.fromBits(0,0,false) : 0;

            /**
             * Message createdAt.
             * @member {number} createdAt
             * @memberof ws.v1.Message
             * @instance
             */
            Message.prototype.createdAt = $util.Long ? $util.Long.fromBits(0,0,false) : 0;

            /**
             * Message traceId.
             * @member {string} traceId
             * @memberof ws.v1.Message
             * @instance
             */
            Message.prototype.traceId = "";

            /**
             * Message requestId.
             * @member {string} requestId
             * @memberof ws.v1.Message
             * @instance
             */
            Message.prototype.requestId = "";

            /**
             * Message traceparent.
             * @member {string} traceparent
             * @memberof ws.v1.Message
             * @instance
             */
            Message.prototype.traceparent = "";

            /**
             * Message tracestate.
             * @member {string} tracestate
             * @memberof ws.v1.Message
             * @instance
             */
            Message.prototype.tracestate = "";

            /**
             * Creates a new Message instance using the specified properties.
             * @function create
             * @memberof ws.v1.Message
             * @static
             * @param {ws.v1.IMessage=} [properties] Properties to set
             * @returns {ws.v1.Message} Message instance
             */
            Message.create = function create(properties) {
                return new Message(properties);
            };

            /**
             * Encodes the specified Message message. Does not implicitly {@link ws.v1.Message.verify|verify} messages.
             * @function encode
             * @memberof ws.v1.Message
             * @static
             * @param {ws.v1.IMessage} message Message message or plain object to encode
             * @param {$protobuf.Writer} [writer] Writer to encode to
             * @returns {$protobuf.Writer} Writer
             */
            Message.encode = function encode(message, writer, q) {
                if (!writer)
                    writer = $Writer.create();
                if (q === undefined)
                    q = 0;
                if (q > $util.recursionLimit)
                    throw Error("max depth exceeded");
                if (message.serverMsgId != null && Object.hasOwnProperty.call(message, "serverMsgId"))
                    writer.uint32(/* id 1, wireType 2 =*/10).string(message.serverMsgId);
                if (message.clientMsgId != null && Object.hasOwnProperty.call(message, "clientMsgId"))
                    writer.uint32(/* id 2, wireType 2 =*/18).string(message.clientMsgId);
                if (message.conversationId != null && Object.hasOwnProperty.call(message, "conversationId"))
                    writer.uint32(/* id 3, wireType 2 =*/26).string(message.conversationId);
                if (message.seq != null && Object.hasOwnProperty.call(message, "seq"))
                    writer.uint32(/* id 4, wireType 0 =*/32).int64(message.seq);
                if (message.senderId != null && Object.hasOwnProperty.call(message, "senderId"))
                    writer.uint32(/* id 5, wireType 2 =*/42).string(message.senderId);
                if (message.receiverId != null && Object.hasOwnProperty.call(message, "receiverId"))
                    writer.uint32(/* id 6, wireType 2 =*/50).string(message.receiverId);
                if (message.groupId != null && Object.hasOwnProperty.call(message, "groupId"))
                    writer.uint32(/* id 7, wireType 2 =*/58).string(message.groupId);
                if (message.chatType != null && Object.hasOwnProperty.call(message, "chatType"))
                    writer.uint32(/* id 8, wireType 2 =*/66).string(message.chatType);
                if (message.contentType != null && Object.hasOwnProperty.call(message, "contentType"))
                    writer.uint32(/* id 9, wireType 2 =*/74).string(message.contentType);
                if (message.content != null && Object.hasOwnProperty.call(message, "content"))
                    writer.uint32(/* id 10, wireType 2 =*/82).string(message.content);
                if (message.contentMetadataJson != null && Object.hasOwnProperty.call(message, "contentMetadataJson"))
                    writer.uint32(/* id 11, wireType 2 =*/90).string(message.contentMetadataJson);
                if (message.messageOrigin != null && Object.hasOwnProperty.call(message, "messageOrigin"))
                    writer.uint32(/* id 12, wireType 2 =*/98).string(message.messageOrigin);
                if (message.agentAccountId != null && Object.hasOwnProperty.call(message, "agentAccountId"))
                    writer.uint32(/* id 13, wireType 2 =*/106).string(message.agentAccountId);
                if (message.triggerServerMsgId != null && Object.hasOwnProperty.call(message, "triggerServerMsgId"))
                    writer.uint32(/* id 14, wireType 2 =*/114).string(message.triggerServerMsgId);
                if (message.agentRunId != null && Object.hasOwnProperty.call(message, "agentRunId"))
                    writer.uint32(/* id 15, wireType 2 =*/122).string(message.agentRunId);
                if (message.allowRecursiveTrigger != null && Object.hasOwnProperty.call(message, "allowRecursiveTrigger"))
                    writer.uint32(/* id 16, wireType 0 =*/128).bool(message.allowRecursiveTrigger);
                if (message.sendTime != null && Object.hasOwnProperty.call(message, "sendTime"))
                    writer.uint32(/* id 17, wireType 0 =*/136).int64(message.sendTime);
                if (message.createdAt != null && Object.hasOwnProperty.call(message, "createdAt"))
                    writer.uint32(/* id 18, wireType 0 =*/144).int64(message.createdAt);
                if (message.traceId != null && Object.hasOwnProperty.call(message, "traceId"))
                    writer.uint32(/* id 19, wireType 2 =*/154).string(message.traceId);
                if (message.requestId != null && Object.hasOwnProperty.call(message, "requestId"))
                    writer.uint32(/* id 20, wireType 2 =*/162).string(message.requestId);
                if (message.traceparent != null && Object.hasOwnProperty.call(message, "traceparent"))
                    writer.uint32(/* id 21, wireType 2 =*/170).string(message.traceparent);
                if (message.tracestate != null && Object.hasOwnProperty.call(message, "tracestate"))
                    writer.uint32(/* id 22, wireType 2 =*/178).string(message.tracestate);
                return writer;
            };

            /**
             * Decodes a Message message from the specified reader or buffer.
             * @function decode
             * @memberof ws.v1.Message
             * @static
             * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
             * @param {number} [length] Message length if known beforehand
             * @returns {ws.v1.Message} Message
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            Message.decode = function decode(reader, length, error, long) {
                if (!(reader instanceof $Reader))
                    reader = $Reader.create(reader);
                if (long === undefined)
                    long = 0;
                if (long > $Reader.recursionLimit)
                    throw Error("maximum nesting depth exceeded");
                let end, message;
                if (length === undefined)
                    end = reader.len;
                else {
                    end = reader.pos + length;
                    if (end > reader.len)
                        throw RangeError("index out of range");
                    length = reader.len;
                    reader.len = end;
                }
                message = new $root.ws.v1.Message();
                while (reader.pos < end) {
                    let tag = reader.uint32();
                    if (tag === error)
                        break;
                    switch (tag >>> 3) {
                    case 1: {
                            message.serverMsgId = reader.string();
                            break;
                        }
                    case 2: {
                            message.clientMsgId = reader.string();
                            break;
                        }
                    case 3: {
                            message.conversationId = reader.string();
                            break;
                        }
                    case 4: {
                            message.seq = reader.int64();
                            break;
                        }
                    case 5: {
                            message.senderId = reader.string();
                            break;
                        }
                    case 6: {
                            message.receiverId = reader.string();
                            break;
                        }
                    case 7: {
                            message.groupId = reader.string();
                            break;
                        }
                    case 8: {
                            message.chatType = reader.string();
                            break;
                        }
                    case 9: {
                            message.contentType = reader.string();
                            break;
                        }
                    case 10: {
                            message.content = reader.string();
                            break;
                        }
                    case 11: {
                            message.contentMetadataJson = reader.string();
                            break;
                        }
                    case 12: {
                            message.messageOrigin = reader.string();
                            break;
                        }
                    case 13: {
                            message.agentAccountId = reader.string();
                            break;
                        }
                    case 14: {
                            message.triggerServerMsgId = reader.string();
                            break;
                        }
                    case 15: {
                            message.agentRunId = reader.string();
                            break;
                        }
                    case 16: {
                            message.allowRecursiveTrigger = reader.bool();
                            break;
                        }
                    case 17: {
                            message.sendTime = reader.int64();
                            break;
                        }
                    case 18: {
                            message.createdAt = reader.int64();
                            break;
                        }
                    case 19: {
                            message.traceId = reader.string();
                            break;
                        }
                    case 20: {
                            message.requestId = reader.string();
                            break;
                        }
                    case 21: {
                            message.traceparent = reader.string();
                            break;
                        }
                    case 22: {
                            message.tracestate = reader.string();
                            break;
                        }
                    default:
                        reader.skipType(tag & 7, long);
                        break;
                    }
                }
                if (length !== undefined) {
                    if (reader.pos !== end)
                        throw RangeError("index out of range");
                    reader.len = length;
                }
                return message;
            };

            /**
             * Gets the default type url for Message
             * @function getTypeUrl
             * @memberof ws.v1.Message
             * @static
             * @param {string} [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns {string} The default type url
             */
            Message.getTypeUrl = function getTypeUrl(typeUrlPrefix) {
                if (typeUrlPrefix === undefined) {
                    typeUrlPrefix = "type.googleapis.com";
                }
                return typeUrlPrefix + "/ws.v1.Message";
            };

            return Message;
        })();

        v1.HeartbeatAck = (function() {

            /**
             * Properties of a HeartbeatAck.
             * @memberof ws.v1
             * @interface IHeartbeatAck
             * @property {string|null} [requestId] HeartbeatAck requestId
             * @property {string|null} [traceId] HeartbeatAck traceId
             * @property {string|null} [connectionId] HeartbeatAck connectionId
             * @property {string|null} [userId] HeartbeatAck userId
             * @property {string|null} [instanceId] HeartbeatAck instanceId
             * @property {number|null} [serverTime] HeartbeatAck serverTime
             */

            /**
             * Constructs a new HeartbeatAck.
             * @memberof ws.v1
             * @classdesc Represents a HeartbeatAck.
             * @implements IHeartbeatAck
             * @constructor
             * @param {ws.v1.IHeartbeatAck=} [properties] Properties to set
             */
            function HeartbeatAck(properties) {
                if (properties)
                    for (let keys = Object.keys(properties), i = 0; i < keys.length; ++i)
                        if (properties[keys[i]] != null && keys[i] !== "__proto__")
                            this[keys[i]] = properties[keys[i]];
            }

            /**
             * HeartbeatAck requestId.
             * @member {string} requestId
             * @memberof ws.v1.HeartbeatAck
             * @instance
             */
            HeartbeatAck.prototype.requestId = "";

            /**
             * HeartbeatAck traceId.
             * @member {string} traceId
             * @memberof ws.v1.HeartbeatAck
             * @instance
             */
            HeartbeatAck.prototype.traceId = "";

            /**
             * HeartbeatAck connectionId.
             * @member {string} connectionId
             * @memberof ws.v1.HeartbeatAck
             * @instance
             */
            HeartbeatAck.prototype.connectionId = "";

            /**
             * HeartbeatAck userId.
             * @member {string} userId
             * @memberof ws.v1.HeartbeatAck
             * @instance
             */
            HeartbeatAck.prototype.userId = "";

            /**
             * HeartbeatAck instanceId.
             * @member {string} instanceId
             * @memberof ws.v1.HeartbeatAck
             * @instance
             */
            HeartbeatAck.prototype.instanceId = "";

            /**
             * HeartbeatAck serverTime.
             * @member {number} serverTime
             * @memberof ws.v1.HeartbeatAck
             * @instance
             */
            HeartbeatAck.prototype.serverTime = $util.Long ? $util.Long.fromBits(0,0,false) : 0;

            /**
             * Creates a new HeartbeatAck instance using the specified properties.
             * @function create
             * @memberof ws.v1.HeartbeatAck
             * @static
             * @param {ws.v1.IHeartbeatAck=} [properties] Properties to set
             * @returns {ws.v1.HeartbeatAck} HeartbeatAck instance
             */
            HeartbeatAck.create = function create(properties) {
                return new HeartbeatAck(properties);
            };

            /**
             * Encodes the specified HeartbeatAck message. Does not implicitly {@link ws.v1.HeartbeatAck.verify|verify} messages.
             * @function encode
             * @memberof ws.v1.HeartbeatAck
             * @static
             * @param {ws.v1.IHeartbeatAck} message HeartbeatAck message or plain object to encode
             * @param {$protobuf.Writer} [writer] Writer to encode to
             * @returns {$protobuf.Writer} Writer
             */
            HeartbeatAck.encode = function encode(message, writer, q) {
                if (!writer)
                    writer = $Writer.create();
                if (q === undefined)
                    q = 0;
                if (q > $util.recursionLimit)
                    throw Error("max depth exceeded");
                if (message.requestId != null && Object.hasOwnProperty.call(message, "requestId"))
                    writer.uint32(/* id 1, wireType 2 =*/10).string(message.requestId);
                if (message.traceId != null && Object.hasOwnProperty.call(message, "traceId"))
                    writer.uint32(/* id 2, wireType 2 =*/18).string(message.traceId);
                if (message.connectionId != null && Object.hasOwnProperty.call(message, "connectionId"))
                    writer.uint32(/* id 3, wireType 2 =*/26).string(message.connectionId);
                if (message.userId != null && Object.hasOwnProperty.call(message, "userId"))
                    writer.uint32(/* id 4, wireType 2 =*/34).string(message.userId);
                if (message.instanceId != null && Object.hasOwnProperty.call(message, "instanceId"))
                    writer.uint32(/* id 5, wireType 2 =*/42).string(message.instanceId);
                if (message.serverTime != null && Object.hasOwnProperty.call(message, "serverTime"))
                    writer.uint32(/* id 6, wireType 0 =*/48).int64(message.serverTime);
                return writer;
            };

            /**
             * Decodes a HeartbeatAck message from the specified reader or buffer.
             * @function decode
             * @memberof ws.v1.HeartbeatAck
             * @static
             * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
             * @param {number} [length] Message length if known beforehand
             * @returns {ws.v1.HeartbeatAck} HeartbeatAck
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            HeartbeatAck.decode = function decode(reader, length, error, long) {
                if (!(reader instanceof $Reader))
                    reader = $Reader.create(reader);
                if (long === undefined)
                    long = 0;
                if (long > $Reader.recursionLimit)
                    throw Error("maximum nesting depth exceeded");
                let end, message;
                if (length === undefined)
                    end = reader.len;
                else {
                    end = reader.pos + length;
                    if (end > reader.len)
                        throw RangeError("index out of range");
                    length = reader.len;
                    reader.len = end;
                }
                message = new $root.ws.v1.HeartbeatAck();
                while (reader.pos < end) {
                    let tag = reader.uint32();
                    if (tag === error)
                        break;
                    switch (tag >>> 3) {
                    case 1: {
                            message.requestId = reader.string();
                            break;
                        }
                    case 2: {
                            message.traceId = reader.string();
                            break;
                        }
                    case 3: {
                            message.connectionId = reader.string();
                            break;
                        }
                    case 4: {
                            message.userId = reader.string();
                            break;
                        }
                    case 5: {
                            message.instanceId = reader.string();
                            break;
                        }
                    case 6: {
                            message.serverTime = reader.int64();
                            break;
                        }
                    default:
                        reader.skipType(tag & 7, long);
                        break;
                    }
                }
                if (length !== undefined) {
                    if (reader.pos !== end)
                        throw RangeError("index out of range");
                    reader.len = length;
                }
                return message;
            };

            /**
             * Gets the default type url for HeartbeatAck
             * @function getTypeUrl
             * @memberof ws.v1.HeartbeatAck
             * @static
             * @param {string} [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns {string} The default type url
             */
            HeartbeatAck.getTypeUrl = function getTypeUrl(typeUrlPrefix) {
                if (typeUrlPrefix === undefined) {
                    typeUrlPrefix = "type.googleapis.com";
                }
                return typeUrlPrefix + "/ws.v1.HeartbeatAck";
            };

            return HeartbeatAck;
        })();

        v1.CommandAck = (function() {

            /**
             * Properties of a CommandAck.
             * @memberof ws.v1
             * @interface ICommandAck
             * @property {string|null} [requestId] CommandAck requestId
             * @property {string|null} [traceId] CommandAck traceId
             * @property {string|null} [command] CommandAck command
             * @property {string|null} [status] CommandAck status
             * @property {ws.v1.ICommandError|null} [error] CommandAck error
             * @property {ws.v1.ISendMessageAck|null} [sendMessage] CommandAck sendMessage
             * @property {ws.v1.IPullMessagesAck|null} [pullMessages] CommandAck pullMessages
             * @property {ws.v1.IGetConversationSeqsAck|null} [getConversationSeqs] CommandAck getConversationSeqs
             * @property {ws.v1.IMarkConversationReadAck|null} [markConversationRead] CommandAck markConversationRead
             * @property {string|null} [dataJson] CommandAck dataJson
             */

            /**
             * Constructs a new CommandAck.
             * @memberof ws.v1
             * @classdesc Represents a CommandAck.
             * @implements ICommandAck
             * @constructor
             * @param {ws.v1.ICommandAck=} [properties] Properties to set
             */
            function CommandAck(properties) {
                if (properties)
                    for (let keys = Object.keys(properties), i = 0; i < keys.length; ++i)
                        if (properties[keys[i]] != null && keys[i] !== "__proto__")
                            this[keys[i]] = properties[keys[i]];
            }

            /**
             * CommandAck requestId.
             * @member {string} requestId
             * @memberof ws.v1.CommandAck
             * @instance
             */
            CommandAck.prototype.requestId = "";

            /**
             * CommandAck traceId.
             * @member {string} traceId
             * @memberof ws.v1.CommandAck
             * @instance
             */
            CommandAck.prototype.traceId = "";

            /**
             * CommandAck command.
             * @member {string} command
             * @memberof ws.v1.CommandAck
             * @instance
             */
            CommandAck.prototype.command = "";

            /**
             * CommandAck status.
             * @member {string} status
             * @memberof ws.v1.CommandAck
             * @instance
             */
            CommandAck.prototype.status = "";

            /**
             * CommandAck error.
             * @member {ws.v1.ICommandError|null|undefined} error
             * @memberof ws.v1.CommandAck
             * @instance
             */
            CommandAck.prototype.error = null;

            /**
             * CommandAck sendMessage.
             * @member {ws.v1.ISendMessageAck|null|undefined} sendMessage
             * @memberof ws.v1.CommandAck
             * @instance
             */
            CommandAck.prototype.sendMessage = null;

            /**
             * CommandAck pullMessages.
             * @member {ws.v1.IPullMessagesAck|null|undefined} pullMessages
             * @memberof ws.v1.CommandAck
             * @instance
             */
            CommandAck.prototype.pullMessages = null;

            /**
             * CommandAck getConversationSeqs.
             * @member {ws.v1.IGetConversationSeqsAck|null|undefined} getConversationSeqs
             * @memberof ws.v1.CommandAck
             * @instance
             */
            CommandAck.prototype.getConversationSeqs = null;

            /**
             * CommandAck markConversationRead.
             * @member {ws.v1.IMarkConversationReadAck|null|undefined} markConversationRead
             * @memberof ws.v1.CommandAck
             * @instance
             */
            CommandAck.prototype.markConversationRead = null;

            /**
             * CommandAck dataJson.
             * @member {string} dataJson
             * @memberof ws.v1.CommandAck
             * @instance
             */
            CommandAck.prototype.dataJson = "";

            // OneOf field names bound to virtual getters and setters
            let $oneOfFields;

            /**
             * CommandAck result.
             * @member {"sendMessage"|"pullMessages"|"getConversationSeqs"|"markConversationRead"|undefined} result
             * @memberof ws.v1.CommandAck
             * @instance
             */
            Object.defineProperty(CommandAck.prototype, "result", {
                get: $util.oneOfGetter($oneOfFields = ["sendMessage", "pullMessages", "getConversationSeqs", "markConversationRead"]),
                set: $util.oneOfSetter($oneOfFields)
            });

            /**
             * Creates a new CommandAck instance using the specified properties.
             * @function create
             * @memberof ws.v1.CommandAck
             * @static
             * @param {ws.v1.ICommandAck=} [properties] Properties to set
             * @returns {ws.v1.CommandAck} CommandAck instance
             */
            CommandAck.create = function create(properties) {
                return new CommandAck(properties);
            };

            /**
             * Encodes the specified CommandAck message. Does not implicitly {@link ws.v1.CommandAck.verify|verify} messages.
             * @function encode
             * @memberof ws.v1.CommandAck
             * @static
             * @param {ws.v1.ICommandAck} message CommandAck message or plain object to encode
             * @param {$protobuf.Writer} [writer] Writer to encode to
             * @returns {$protobuf.Writer} Writer
             */
            CommandAck.encode = function encode(message, writer, q) {
                if (!writer)
                    writer = $Writer.create();
                if (q === undefined)
                    q = 0;
                if (q > $util.recursionLimit)
                    throw Error("max depth exceeded");
                if (message.requestId != null && Object.hasOwnProperty.call(message, "requestId"))
                    writer.uint32(/* id 1, wireType 2 =*/10).string(message.requestId);
                if (message.traceId != null && Object.hasOwnProperty.call(message, "traceId"))
                    writer.uint32(/* id 2, wireType 2 =*/18).string(message.traceId);
                if (message.command != null && Object.hasOwnProperty.call(message, "command"))
                    writer.uint32(/* id 3, wireType 2 =*/26).string(message.command);
                if (message.status != null && Object.hasOwnProperty.call(message, "status"))
                    writer.uint32(/* id 4, wireType 2 =*/34).string(message.status);
                if (message.error != null && Object.hasOwnProperty.call(message, "error"))
                    $root.ws.v1.CommandError.encode(message.error, writer.uint32(/* id 5, wireType 2 =*/42).fork(), q + 1).ldelim();
                if (message.sendMessage != null && Object.hasOwnProperty.call(message, "sendMessage"))
                    $root.ws.v1.SendMessageAck.encode(message.sendMessage, writer.uint32(/* id 6, wireType 2 =*/50).fork(), q + 1).ldelim();
                if (message.pullMessages != null && Object.hasOwnProperty.call(message, "pullMessages"))
                    $root.ws.v1.PullMessagesAck.encode(message.pullMessages, writer.uint32(/* id 7, wireType 2 =*/58).fork(), q + 1).ldelim();
                if (message.getConversationSeqs != null && Object.hasOwnProperty.call(message, "getConversationSeqs"))
                    $root.ws.v1.GetConversationSeqsAck.encode(message.getConversationSeqs, writer.uint32(/* id 8, wireType 2 =*/66).fork(), q + 1).ldelim();
                if (message.markConversationRead != null && Object.hasOwnProperty.call(message, "markConversationRead"))
                    $root.ws.v1.MarkConversationReadAck.encode(message.markConversationRead, writer.uint32(/* id 9, wireType 2 =*/74).fork(), q + 1).ldelim();
                if (message.dataJson != null && Object.hasOwnProperty.call(message, "dataJson"))
                    writer.uint32(/* id 10, wireType 2 =*/82).string(message.dataJson);
                return writer;
            };

            /**
             * Decodes a CommandAck message from the specified reader or buffer.
             * @function decode
             * @memberof ws.v1.CommandAck
             * @static
             * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
             * @param {number} [length] Message length if known beforehand
             * @returns {ws.v1.CommandAck} CommandAck
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            CommandAck.decode = function decode(reader, length, error, long) {
                if (!(reader instanceof $Reader))
                    reader = $Reader.create(reader);
                if (long === undefined)
                    long = 0;
                if (long > $Reader.recursionLimit)
                    throw Error("maximum nesting depth exceeded");
                let end, message;
                if (length === undefined)
                    end = reader.len;
                else {
                    end = reader.pos + length;
                    if (end > reader.len)
                        throw RangeError("index out of range");
                    length = reader.len;
                    reader.len = end;
                }
                message = new $root.ws.v1.CommandAck();
                while (reader.pos < end) {
                    let tag = reader.uint32();
                    if (tag === error)
                        break;
                    switch (tag >>> 3) {
                    case 1: {
                            message.requestId = reader.string();
                            break;
                        }
                    case 2: {
                            message.traceId = reader.string();
                            break;
                        }
                    case 3: {
                            message.command = reader.string();
                            break;
                        }
                    case 4: {
                            message.status = reader.string();
                            break;
                        }
                    case 5: {
                            message.error = $root.ws.v1.CommandError.decode(reader, reader.uint32(), undefined, long + 1);
                            break;
                        }
                    case 6: {
                            message.sendMessage = $root.ws.v1.SendMessageAck.decode(reader, reader.uint32(), undefined, long + 1);
                            break;
                        }
                    case 7: {
                            message.pullMessages = $root.ws.v1.PullMessagesAck.decode(reader, reader.uint32(), undefined, long + 1);
                            break;
                        }
                    case 8: {
                            message.getConversationSeqs = $root.ws.v1.GetConversationSeqsAck.decode(reader, reader.uint32(), undefined, long + 1);
                            break;
                        }
                    case 9: {
                            message.markConversationRead = $root.ws.v1.MarkConversationReadAck.decode(reader, reader.uint32(), undefined, long + 1);
                            break;
                        }
                    case 10: {
                            message.dataJson = reader.string();
                            break;
                        }
                    default:
                        reader.skipType(tag & 7, long);
                        break;
                    }
                }
                if (length !== undefined) {
                    if (reader.pos !== end)
                        throw RangeError("index out of range");
                    reader.len = length;
                }
                return message;
            };

            /**
             * Gets the default type url for CommandAck
             * @function getTypeUrl
             * @memberof ws.v1.CommandAck
             * @static
             * @param {string} [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns {string} The default type url
             */
            CommandAck.getTypeUrl = function getTypeUrl(typeUrlPrefix) {
                if (typeUrlPrefix === undefined) {
                    typeUrlPrefix = "type.googleapis.com";
                }
                return typeUrlPrefix + "/ws.v1.CommandAck";
            };

            return CommandAck;
        })();

        v1.CommandError = (function() {

            /**
             * Properties of a CommandError.
             * @memberof ws.v1
             * @interface ICommandError
             * @property {string|null} [code] CommandError code
             * @property {string|null} [message] CommandError message
             */

            /**
             * Constructs a new CommandError.
             * @memberof ws.v1
             * @classdesc Represents a CommandError.
             * @implements ICommandError
             * @constructor
             * @param {ws.v1.ICommandError=} [properties] Properties to set
             */
            function CommandError(properties) {
                if (properties)
                    for (let keys = Object.keys(properties), i = 0; i < keys.length; ++i)
                        if (properties[keys[i]] != null && keys[i] !== "__proto__")
                            this[keys[i]] = properties[keys[i]];
            }

            /**
             * CommandError code.
             * @member {string} code
             * @memberof ws.v1.CommandError
             * @instance
             */
            CommandError.prototype.code = "";

            /**
             * CommandError message.
             * @member {string} message
             * @memberof ws.v1.CommandError
             * @instance
             */
            CommandError.prototype.message = "";

            /**
             * Creates a new CommandError instance using the specified properties.
             * @function create
             * @memberof ws.v1.CommandError
             * @static
             * @param {ws.v1.ICommandError=} [properties] Properties to set
             * @returns {ws.v1.CommandError} CommandError instance
             */
            CommandError.create = function create(properties) {
                return new CommandError(properties);
            };

            /**
             * Encodes the specified CommandError message. Does not implicitly {@link ws.v1.CommandError.verify|verify} messages.
             * @function encode
             * @memberof ws.v1.CommandError
             * @static
             * @param {ws.v1.ICommandError} message CommandError message or plain object to encode
             * @param {$protobuf.Writer} [writer] Writer to encode to
             * @returns {$protobuf.Writer} Writer
             */
            CommandError.encode = function encode(message, writer, q) {
                if (!writer)
                    writer = $Writer.create();
                if (q === undefined)
                    q = 0;
                if (q > $util.recursionLimit)
                    throw Error("max depth exceeded");
                if (message.code != null && Object.hasOwnProperty.call(message, "code"))
                    writer.uint32(/* id 1, wireType 2 =*/10).string(message.code);
                if (message.message != null && Object.hasOwnProperty.call(message, "message"))
                    writer.uint32(/* id 2, wireType 2 =*/18).string(message.message);
                return writer;
            };

            /**
             * Decodes a CommandError message from the specified reader or buffer.
             * @function decode
             * @memberof ws.v1.CommandError
             * @static
             * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
             * @param {number} [length] Message length if known beforehand
             * @returns {ws.v1.CommandError} CommandError
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            CommandError.decode = function decode(reader, length, error, long) {
                if (!(reader instanceof $Reader))
                    reader = $Reader.create(reader);
                if (long === undefined)
                    long = 0;
                if (long > $Reader.recursionLimit)
                    throw Error("maximum nesting depth exceeded");
                let end, message;
                if (length === undefined)
                    end = reader.len;
                else {
                    end = reader.pos + length;
                    if (end > reader.len)
                        throw RangeError("index out of range");
                    length = reader.len;
                    reader.len = end;
                }
                message = new $root.ws.v1.CommandError();
                while (reader.pos < end) {
                    let tag = reader.uint32();
                    if (tag === error)
                        break;
                    switch (tag >>> 3) {
                    case 1: {
                            message.code = reader.string();
                            break;
                        }
                    case 2: {
                            message.message = reader.string();
                            break;
                        }
                    default:
                        reader.skipType(tag & 7, long);
                        break;
                    }
                }
                if (length !== undefined) {
                    if (reader.pos !== end)
                        throw RangeError("index out of range");
                    reader.len = length;
                }
                return message;
            };

            /**
             * Gets the default type url for CommandError
             * @function getTypeUrl
             * @memberof ws.v1.CommandError
             * @static
             * @param {string} [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns {string} The default type url
             */
            CommandError.getTypeUrl = function getTypeUrl(typeUrlPrefix) {
                if (typeUrlPrefix === undefined) {
                    typeUrlPrefix = "type.googleapis.com";
                }
                return typeUrlPrefix + "/ws.v1.CommandError";
            };

            return CommandError;
        })();

        v1.SendMessageAck = (function() {

            /**
             * Properties of a SendMessageAck.
             * @memberof ws.v1
             * @interface ISendMessageAck
             * @property {ws.v1.IMessage|null} [message] SendMessageAck message
             * @property {boolean|null} [deduplicated] SendMessageAck deduplicated
             */

            /**
             * Constructs a new SendMessageAck.
             * @memberof ws.v1
             * @classdesc Represents a SendMessageAck.
             * @implements ISendMessageAck
             * @constructor
             * @param {ws.v1.ISendMessageAck=} [properties] Properties to set
             */
            function SendMessageAck(properties) {
                if (properties)
                    for (let keys = Object.keys(properties), i = 0; i < keys.length; ++i)
                        if (properties[keys[i]] != null && keys[i] !== "__proto__")
                            this[keys[i]] = properties[keys[i]];
            }

            /**
             * SendMessageAck message.
             * @member {ws.v1.IMessage|null|undefined} message
             * @memberof ws.v1.SendMessageAck
             * @instance
             */
            SendMessageAck.prototype.message = null;

            /**
             * SendMessageAck deduplicated.
             * @member {boolean} deduplicated
             * @memberof ws.v1.SendMessageAck
             * @instance
             */
            SendMessageAck.prototype.deduplicated = false;

            /**
             * Creates a new SendMessageAck instance using the specified properties.
             * @function create
             * @memberof ws.v1.SendMessageAck
             * @static
             * @param {ws.v1.ISendMessageAck=} [properties] Properties to set
             * @returns {ws.v1.SendMessageAck} SendMessageAck instance
             */
            SendMessageAck.create = function create(properties) {
                return new SendMessageAck(properties);
            };

            /**
             * Encodes the specified SendMessageAck message. Does not implicitly {@link ws.v1.SendMessageAck.verify|verify} messages.
             * @function encode
             * @memberof ws.v1.SendMessageAck
             * @static
             * @param {ws.v1.ISendMessageAck} message SendMessageAck message or plain object to encode
             * @param {$protobuf.Writer} [writer] Writer to encode to
             * @returns {$protobuf.Writer} Writer
             */
            SendMessageAck.encode = function encode(message, writer, q) {
                if (!writer)
                    writer = $Writer.create();
                if (q === undefined)
                    q = 0;
                if (q > $util.recursionLimit)
                    throw Error("max depth exceeded");
                if (message.message != null && Object.hasOwnProperty.call(message, "message"))
                    $root.ws.v1.Message.encode(message.message, writer.uint32(/* id 1, wireType 2 =*/10).fork(), q + 1).ldelim();
                if (message.deduplicated != null && Object.hasOwnProperty.call(message, "deduplicated"))
                    writer.uint32(/* id 2, wireType 0 =*/16).bool(message.deduplicated);
                return writer;
            };

            /**
             * Decodes a SendMessageAck message from the specified reader or buffer.
             * @function decode
             * @memberof ws.v1.SendMessageAck
             * @static
             * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
             * @param {number} [length] Message length if known beforehand
             * @returns {ws.v1.SendMessageAck} SendMessageAck
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            SendMessageAck.decode = function decode(reader, length, error, long) {
                if (!(reader instanceof $Reader))
                    reader = $Reader.create(reader);
                if (long === undefined)
                    long = 0;
                if (long > $Reader.recursionLimit)
                    throw Error("maximum nesting depth exceeded");
                let end, message;
                if (length === undefined)
                    end = reader.len;
                else {
                    end = reader.pos + length;
                    if (end > reader.len)
                        throw RangeError("index out of range");
                    length = reader.len;
                    reader.len = end;
                }
                message = new $root.ws.v1.SendMessageAck();
                while (reader.pos < end) {
                    let tag = reader.uint32();
                    if (tag === error)
                        break;
                    switch (tag >>> 3) {
                    case 1: {
                            message.message = $root.ws.v1.Message.decode(reader, reader.uint32(), undefined, long + 1);
                            break;
                        }
                    case 2: {
                            message.deduplicated = reader.bool();
                            break;
                        }
                    default:
                        reader.skipType(tag & 7, long);
                        break;
                    }
                }
                if (length !== undefined) {
                    if (reader.pos !== end)
                        throw RangeError("index out of range");
                    reader.len = length;
                }
                return message;
            };

            /**
             * Gets the default type url for SendMessageAck
             * @function getTypeUrl
             * @memberof ws.v1.SendMessageAck
             * @static
             * @param {string} [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns {string} The default type url
             */
            SendMessageAck.getTypeUrl = function getTypeUrl(typeUrlPrefix) {
                if (typeUrlPrefix === undefined) {
                    typeUrlPrefix = "type.googleapis.com";
                }
                return typeUrlPrefix + "/ws.v1.SendMessageAck";
            };

            return SendMessageAck;
        })();

        v1.PullMessagesAck = (function() {

            /**
             * Properties of a PullMessagesAck.
             * @memberof ws.v1
             * @interface IPullMessagesAck
             * @property {Array.<ws.v1.IMessage>|null} [messages] PullMessagesAck messages
             * @property {boolean|null} [isEnd] PullMessagesAck isEnd
             * @property {number|null} [nextSeq] PullMessagesAck nextSeq
             */

            /**
             * Constructs a new PullMessagesAck.
             * @memberof ws.v1
             * @classdesc Represents a PullMessagesAck.
             * @implements IPullMessagesAck
             * @constructor
             * @param {ws.v1.IPullMessagesAck=} [properties] Properties to set
             */
            function PullMessagesAck(properties) {
                this.messages = [];
                if (properties)
                    for (let keys = Object.keys(properties), i = 0; i < keys.length; ++i)
                        if (properties[keys[i]] != null && keys[i] !== "__proto__")
                            this[keys[i]] = properties[keys[i]];
            }

            /**
             * PullMessagesAck messages.
             * @member {Array.<ws.v1.IMessage>} messages
             * @memberof ws.v1.PullMessagesAck
             * @instance
             */
            PullMessagesAck.prototype.messages = $util.emptyArray;

            /**
             * PullMessagesAck isEnd.
             * @member {boolean} isEnd
             * @memberof ws.v1.PullMessagesAck
             * @instance
             */
            PullMessagesAck.prototype.isEnd = false;

            /**
             * PullMessagesAck nextSeq.
             * @member {number} nextSeq
             * @memberof ws.v1.PullMessagesAck
             * @instance
             */
            PullMessagesAck.prototype.nextSeq = $util.Long ? $util.Long.fromBits(0,0,false) : 0;

            /**
             * Creates a new PullMessagesAck instance using the specified properties.
             * @function create
             * @memberof ws.v1.PullMessagesAck
             * @static
             * @param {ws.v1.IPullMessagesAck=} [properties] Properties to set
             * @returns {ws.v1.PullMessagesAck} PullMessagesAck instance
             */
            PullMessagesAck.create = function create(properties) {
                return new PullMessagesAck(properties);
            };

            /**
             * Encodes the specified PullMessagesAck message. Does not implicitly {@link ws.v1.PullMessagesAck.verify|verify} messages.
             * @function encode
             * @memberof ws.v1.PullMessagesAck
             * @static
             * @param {ws.v1.IPullMessagesAck} message PullMessagesAck message or plain object to encode
             * @param {$protobuf.Writer} [writer] Writer to encode to
             * @returns {$protobuf.Writer} Writer
             */
            PullMessagesAck.encode = function encode(message, writer, q) {
                if (!writer)
                    writer = $Writer.create();
                if (q === undefined)
                    q = 0;
                if (q > $util.recursionLimit)
                    throw Error("max depth exceeded");
                if (message.messages != null && message.messages.length)
                    for (let i = 0; i < message.messages.length; ++i)
                        $root.ws.v1.Message.encode(message.messages[i], writer.uint32(/* id 1, wireType 2 =*/10).fork(), q + 1).ldelim();
                if (message.isEnd != null && Object.hasOwnProperty.call(message, "isEnd"))
                    writer.uint32(/* id 2, wireType 0 =*/16).bool(message.isEnd);
                if (message.nextSeq != null && Object.hasOwnProperty.call(message, "nextSeq"))
                    writer.uint32(/* id 3, wireType 0 =*/24).int64(message.nextSeq);
                return writer;
            };

            /**
             * Decodes a PullMessagesAck message from the specified reader or buffer.
             * @function decode
             * @memberof ws.v1.PullMessagesAck
             * @static
             * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
             * @param {number} [length] Message length if known beforehand
             * @returns {ws.v1.PullMessagesAck} PullMessagesAck
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            PullMessagesAck.decode = function decode(reader, length, error, long) {
                if (!(reader instanceof $Reader))
                    reader = $Reader.create(reader);
                if (long === undefined)
                    long = 0;
                if (long > $Reader.recursionLimit)
                    throw Error("maximum nesting depth exceeded");
                let end, message;
                if (length === undefined)
                    end = reader.len;
                else {
                    end = reader.pos + length;
                    if (end > reader.len)
                        throw RangeError("index out of range");
                    length = reader.len;
                    reader.len = end;
                }
                message = new $root.ws.v1.PullMessagesAck();
                while (reader.pos < end) {
                    let tag = reader.uint32();
                    if (tag === error)
                        break;
                    switch (tag >>> 3) {
                    case 1: {
                            if (!(message.messages && message.messages.length))
                                message.messages = [];
                            message.messages.push($root.ws.v1.Message.decode(reader, reader.uint32(), undefined, long + 1));
                            break;
                        }
                    case 2: {
                            message.isEnd = reader.bool();
                            break;
                        }
                    case 3: {
                            message.nextSeq = reader.int64();
                            break;
                        }
                    default:
                        reader.skipType(tag & 7, long);
                        break;
                    }
                }
                if (length !== undefined) {
                    if (reader.pos !== end)
                        throw RangeError("index out of range");
                    reader.len = length;
                }
                return message;
            };

            /**
             * Gets the default type url for PullMessagesAck
             * @function getTypeUrl
             * @memberof ws.v1.PullMessagesAck
             * @static
             * @param {string} [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns {string} The default type url
             */
            PullMessagesAck.getTypeUrl = function getTypeUrl(typeUrlPrefix) {
                if (typeUrlPrefix === undefined) {
                    typeUrlPrefix = "type.googleapis.com";
                }
                return typeUrlPrefix + "/ws.v1.PullMessagesAck";
            };

            return PullMessagesAck;
        })();

        v1.ConversationSeqState = (function() {

            /**
             * Properties of a ConversationSeqState.
             * @memberof ws.v1
             * @interface IConversationSeqState
             * @property {string|null} [conversationId] ConversationSeqState conversationId
             * @property {number|null} [maxSeq] ConversationSeqState maxSeq
             * @property {number|null} [hasReadSeq] ConversationSeqState hasReadSeq
             * @property {number|null} [unreadCount] ConversationSeqState unreadCount
             * @property {number|null} [maxSeqTime] ConversationSeqState maxSeqTime
             * @property {ws.v1.IMessage|null} [lastMessage] ConversationSeqState lastMessage
             */

            /**
             * Constructs a new ConversationSeqState.
             * @memberof ws.v1
             * @classdesc Represents a ConversationSeqState.
             * @implements IConversationSeqState
             * @constructor
             * @param {ws.v1.IConversationSeqState=} [properties] Properties to set
             */
            function ConversationSeqState(properties) {
                if (properties)
                    for (let keys = Object.keys(properties), i = 0; i < keys.length; ++i)
                        if (properties[keys[i]] != null && keys[i] !== "__proto__")
                            this[keys[i]] = properties[keys[i]];
            }

            /**
             * ConversationSeqState conversationId.
             * @member {string} conversationId
             * @memberof ws.v1.ConversationSeqState
             * @instance
             */
            ConversationSeqState.prototype.conversationId = "";

            /**
             * ConversationSeqState maxSeq.
             * @member {number} maxSeq
             * @memberof ws.v1.ConversationSeqState
             * @instance
             */
            ConversationSeqState.prototype.maxSeq = $util.Long ? $util.Long.fromBits(0,0,false) : 0;

            /**
             * ConversationSeqState hasReadSeq.
             * @member {number} hasReadSeq
             * @memberof ws.v1.ConversationSeqState
             * @instance
             */
            ConversationSeqState.prototype.hasReadSeq = $util.Long ? $util.Long.fromBits(0,0,false) : 0;

            /**
             * ConversationSeqState unreadCount.
             * @member {number} unreadCount
             * @memberof ws.v1.ConversationSeqState
             * @instance
             */
            ConversationSeqState.prototype.unreadCount = $util.Long ? $util.Long.fromBits(0,0,false) : 0;

            /**
             * ConversationSeqState maxSeqTime.
             * @member {number} maxSeqTime
             * @memberof ws.v1.ConversationSeqState
             * @instance
             */
            ConversationSeqState.prototype.maxSeqTime = $util.Long ? $util.Long.fromBits(0,0,false) : 0;

            /**
             * ConversationSeqState lastMessage.
             * @member {ws.v1.IMessage|null|undefined} lastMessage
             * @memberof ws.v1.ConversationSeqState
             * @instance
             */
            ConversationSeqState.prototype.lastMessage = null;

            /**
             * Creates a new ConversationSeqState instance using the specified properties.
             * @function create
             * @memberof ws.v1.ConversationSeqState
             * @static
             * @param {ws.v1.IConversationSeqState=} [properties] Properties to set
             * @returns {ws.v1.ConversationSeqState} ConversationSeqState instance
             */
            ConversationSeqState.create = function create(properties) {
                return new ConversationSeqState(properties);
            };

            /**
             * Encodes the specified ConversationSeqState message. Does not implicitly {@link ws.v1.ConversationSeqState.verify|verify} messages.
             * @function encode
             * @memberof ws.v1.ConversationSeqState
             * @static
             * @param {ws.v1.IConversationSeqState} message ConversationSeqState message or plain object to encode
             * @param {$protobuf.Writer} [writer] Writer to encode to
             * @returns {$protobuf.Writer} Writer
             */
            ConversationSeqState.encode = function encode(message, writer, q) {
                if (!writer)
                    writer = $Writer.create();
                if (q === undefined)
                    q = 0;
                if (q > $util.recursionLimit)
                    throw Error("max depth exceeded");
                if (message.conversationId != null && Object.hasOwnProperty.call(message, "conversationId"))
                    writer.uint32(/* id 1, wireType 2 =*/10).string(message.conversationId);
                if (message.maxSeq != null && Object.hasOwnProperty.call(message, "maxSeq"))
                    writer.uint32(/* id 2, wireType 0 =*/16).int64(message.maxSeq);
                if (message.hasReadSeq != null && Object.hasOwnProperty.call(message, "hasReadSeq"))
                    writer.uint32(/* id 3, wireType 0 =*/24).int64(message.hasReadSeq);
                if (message.unreadCount != null && Object.hasOwnProperty.call(message, "unreadCount"))
                    writer.uint32(/* id 4, wireType 0 =*/32).int64(message.unreadCount);
                if (message.maxSeqTime != null && Object.hasOwnProperty.call(message, "maxSeqTime"))
                    writer.uint32(/* id 5, wireType 0 =*/40).int64(message.maxSeqTime);
                if (message.lastMessage != null && Object.hasOwnProperty.call(message, "lastMessage"))
                    $root.ws.v1.Message.encode(message.lastMessage, writer.uint32(/* id 6, wireType 2 =*/50).fork(), q + 1).ldelim();
                return writer;
            };

            /**
             * Decodes a ConversationSeqState message from the specified reader or buffer.
             * @function decode
             * @memberof ws.v1.ConversationSeqState
             * @static
             * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
             * @param {number} [length] Message length if known beforehand
             * @returns {ws.v1.ConversationSeqState} ConversationSeqState
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            ConversationSeqState.decode = function decode(reader, length, error, long) {
                if (!(reader instanceof $Reader))
                    reader = $Reader.create(reader);
                if (long === undefined)
                    long = 0;
                if (long > $Reader.recursionLimit)
                    throw Error("maximum nesting depth exceeded");
                let end, message;
                if (length === undefined)
                    end = reader.len;
                else {
                    end = reader.pos + length;
                    if (end > reader.len)
                        throw RangeError("index out of range");
                    length = reader.len;
                    reader.len = end;
                }
                message = new $root.ws.v1.ConversationSeqState();
                while (reader.pos < end) {
                    let tag = reader.uint32();
                    if (tag === error)
                        break;
                    switch (tag >>> 3) {
                    case 1: {
                            message.conversationId = reader.string();
                            break;
                        }
                    case 2: {
                            message.maxSeq = reader.int64();
                            break;
                        }
                    case 3: {
                            message.hasReadSeq = reader.int64();
                            break;
                        }
                    case 4: {
                            message.unreadCount = reader.int64();
                            break;
                        }
                    case 5: {
                            message.maxSeqTime = reader.int64();
                            break;
                        }
                    case 6: {
                            message.lastMessage = $root.ws.v1.Message.decode(reader, reader.uint32(), undefined, long + 1);
                            break;
                        }
                    default:
                        reader.skipType(tag & 7, long);
                        break;
                    }
                }
                if (length !== undefined) {
                    if (reader.pos !== end)
                        throw RangeError("index out of range");
                    reader.len = length;
                }
                return message;
            };

            /**
             * Gets the default type url for ConversationSeqState
             * @function getTypeUrl
             * @memberof ws.v1.ConversationSeqState
             * @static
             * @param {string} [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns {string} The default type url
             */
            ConversationSeqState.getTypeUrl = function getTypeUrl(typeUrlPrefix) {
                if (typeUrlPrefix === undefined) {
                    typeUrlPrefix = "type.googleapis.com";
                }
                return typeUrlPrefix + "/ws.v1.ConversationSeqState";
            };

            return ConversationSeqState;
        })();

        v1.GetConversationSeqsAck = (function() {

            /**
             * Properties of a GetConversationSeqsAck.
             * @memberof ws.v1
             * @interface IGetConversationSeqsAck
             * @property {Array.<ws.v1.IConversationSeqState>|null} [states] GetConversationSeqsAck states
             */

            /**
             * Constructs a new GetConversationSeqsAck.
             * @memberof ws.v1
             * @classdesc Represents a GetConversationSeqsAck.
             * @implements IGetConversationSeqsAck
             * @constructor
             * @param {ws.v1.IGetConversationSeqsAck=} [properties] Properties to set
             */
            function GetConversationSeqsAck(properties) {
                this.states = [];
                if (properties)
                    for (let keys = Object.keys(properties), i = 0; i < keys.length; ++i)
                        if (properties[keys[i]] != null && keys[i] !== "__proto__")
                            this[keys[i]] = properties[keys[i]];
            }

            /**
             * GetConversationSeqsAck states.
             * @member {Array.<ws.v1.IConversationSeqState>} states
             * @memberof ws.v1.GetConversationSeqsAck
             * @instance
             */
            GetConversationSeqsAck.prototype.states = $util.emptyArray;

            /**
             * Creates a new GetConversationSeqsAck instance using the specified properties.
             * @function create
             * @memberof ws.v1.GetConversationSeqsAck
             * @static
             * @param {ws.v1.IGetConversationSeqsAck=} [properties] Properties to set
             * @returns {ws.v1.GetConversationSeqsAck} GetConversationSeqsAck instance
             */
            GetConversationSeqsAck.create = function create(properties) {
                return new GetConversationSeqsAck(properties);
            };

            /**
             * Encodes the specified GetConversationSeqsAck message. Does not implicitly {@link ws.v1.GetConversationSeqsAck.verify|verify} messages.
             * @function encode
             * @memberof ws.v1.GetConversationSeqsAck
             * @static
             * @param {ws.v1.IGetConversationSeqsAck} message GetConversationSeqsAck message or plain object to encode
             * @param {$protobuf.Writer} [writer] Writer to encode to
             * @returns {$protobuf.Writer} Writer
             */
            GetConversationSeqsAck.encode = function encode(message, writer, q) {
                if (!writer)
                    writer = $Writer.create();
                if (q === undefined)
                    q = 0;
                if (q > $util.recursionLimit)
                    throw Error("max depth exceeded");
                if (message.states != null && message.states.length)
                    for (let i = 0; i < message.states.length; ++i)
                        $root.ws.v1.ConversationSeqState.encode(message.states[i], writer.uint32(/* id 1, wireType 2 =*/10).fork(), q + 1).ldelim();
                return writer;
            };

            /**
             * Decodes a GetConversationSeqsAck message from the specified reader or buffer.
             * @function decode
             * @memberof ws.v1.GetConversationSeqsAck
             * @static
             * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
             * @param {number} [length] Message length if known beforehand
             * @returns {ws.v1.GetConversationSeqsAck} GetConversationSeqsAck
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            GetConversationSeqsAck.decode = function decode(reader, length, error, long) {
                if (!(reader instanceof $Reader))
                    reader = $Reader.create(reader);
                if (long === undefined)
                    long = 0;
                if (long > $Reader.recursionLimit)
                    throw Error("maximum nesting depth exceeded");
                let end, message;
                if (length === undefined)
                    end = reader.len;
                else {
                    end = reader.pos + length;
                    if (end > reader.len)
                        throw RangeError("index out of range");
                    length = reader.len;
                    reader.len = end;
                }
                message = new $root.ws.v1.GetConversationSeqsAck();
                while (reader.pos < end) {
                    let tag = reader.uint32();
                    if (tag === error)
                        break;
                    switch (tag >>> 3) {
                    case 1: {
                            if (!(message.states && message.states.length))
                                message.states = [];
                            message.states.push($root.ws.v1.ConversationSeqState.decode(reader, reader.uint32(), undefined, long + 1));
                            break;
                        }
                    default:
                        reader.skipType(tag & 7, long);
                        break;
                    }
                }
                if (length !== undefined) {
                    if (reader.pos !== end)
                        throw RangeError("index out of range");
                    reader.len = length;
                }
                return message;
            };

            /**
             * Gets the default type url for GetConversationSeqsAck
             * @function getTypeUrl
             * @memberof ws.v1.GetConversationSeqsAck
             * @static
             * @param {string} [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns {string} The default type url
             */
            GetConversationSeqsAck.getTypeUrl = function getTypeUrl(typeUrlPrefix) {
                if (typeUrlPrefix === undefined) {
                    typeUrlPrefix = "type.googleapis.com";
                }
                return typeUrlPrefix + "/ws.v1.GetConversationSeqsAck";
            };

            return GetConversationSeqsAck;
        })();

        v1.MarkConversationReadAck = (function() {

            /**
             * Properties of a MarkConversationReadAck.
             * @memberof ws.v1
             * @interface IMarkConversationReadAck
             * @property {string|null} [conversationId] MarkConversationReadAck conversationId
             * @property {number|null} [hasReadSeq] MarkConversationReadAck hasReadSeq
             * @property {number|null} [maxSeq] MarkConversationReadAck maxSeq
             * @property {number|null} [unreadCount] MarkConversationReadAck unreadCount
             * @property {boolean|null} [updated] MarkConversationReadAck updated
             */

            /**
             * Constructs a new MarkConversationReadAck.
             * @memberof ws.v1
             * @classdesc Represents a MarkConversationReadAck.
             * @implements IMarkConversationReadAck
             * @constructor
             * @param {ws.v1.IMarkConversationReadAck=} [properties] Properties to set
             */
            function MarkConversationReadAck(properties) {
                if (properties)
                    for (let keys = Object.keys(properties), i = 0; i < keys.length; ++i)
                        if (properties[keys[i]] != null && keys[i] !== "__proto__")
                            this[keys[i]] = properties[keys[i]];
            }

            /**
             * MarkConversationReadAck conversationId.
             * @member {string} conversationId
             * @memberof ws.v1.MarkConversationReadAck
             * @instance
             */
            MarkConversationReadAck.prototype.conversationId = "";

            /**
             * MarkConversationReadAck hasReadSeq.
             * @member {number} hasReadSeq
             * @memberof ws.v1.MarkConversationReadAck
             * @instance
             */
            MarkConversationReadAck.prototype.hasReadSeq = $util.Long ? $util.Long.fromBits(0,0,false) : 0;

            /**
             * MarkConversationReadAck maxSeq.
             * @member {number} maxSeq
             * @memberof ws.v1.MarkConversationReadAck
             * @instance
             */
            MarkConversationReadAck.prototype.maxSeq = $util.Long ? $util.Long.fromBits(0,0,false) : 0;

            /**
             * MarkConversationReadAck unreadCount.
             * @member {number} unreadCount
             * @memberof ws.v1.MarkConversationReadAck
             * @instance
             */
            MarkConversationReadAck.prototype.unreadCount = $util.Long ? $util.Long.fromBits(0,0,false) : 0;

            /**
             * MarkConversationReadAck updated.
             * @member {boolean} updated
             * @memberof ws.v1.MarkConversationReadAck
             * @instance
             */
            MarkConversationReadAck.prototype.updated = false;

            /**
             * Creates a new MarkConversationReadAck instance using the specified properties.
             * @function create
             * @memberof ws.v1.MarkConversationReadAck
             * @static
             * @param {ws.v1.IMarkConversationReadAck=} [properties] Properties to set
             * @returns {ws.v1.MarkConversationReadAck} MarkConversationReadAck instance
             */
            MarkConversationReadAck.create = function create(properties) {
                return new MarkConversationReadAck(properties);
            };

            /**
             * Encodes the specified MarkConversationReadAck message. Does not implicitly {@link ws.v1.MarkConversationReadAck.verify|verify} messages.
             * @function encode
             * @memberof ws.v1.MarkConversationReadAck
             * @static
             * @param {ws.v1.IMarkConversationReadAck} message MarkConversationReadAck message or plain object to encode
             * @param {$protobuf.Writer} [writer] Writer to encode to
             * @returns {$protobuf.Writer} Writer
             */
            MarkConversationReadAck.encode = function encode(message, writer, q) {
                if (!writer)
                    writer = $Writer.create();
                if (q === undefined)
                    q = 0;
                if (q > $util.recursionLimit)
                    throw Error("max depth exceeded");
                if (message.conversationId != null && Object.hasOwnProperty.call(message, "conversationId"))
                    writer.uint32(/* id 1, wireType 2 =*/10).string(message.conversationId);
                if (message.hasReadSeq != null && Object.hasOwnProperty.call(message, "hasReadSeq"))
                    writer.uint32(/* id 2, wireType 0 =*/16).int64(message.hasReadSeq);
                if (message.maxSeq != null && Object.hasOwnProperty.call(message, "maxSeq"))
                    writer.uint32(/* id 3, wireType 0 =*/24).int64(message.maxSeq);
                if (message.unreadCount != null && Object.hasOwnProperty.call(message, "unreadCount"))
                    writer.uint32(/* id 4, wireType 0 =*/32).int64(message.unreadCount);
                if (message.updated != null && Object.hasOwnProperty.call(message, "updated"))
                    writer.uint32(/* id 5, wireType 0 =*/40).bool(message.updated);
                return writer;
            };

            /**
             * Decodes a MarkConversationReadAck message from the specified reader or buffer.
             * @function decode
             * @memberof ws.v1.MarkConversationReadAck
             * @static
             * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
             * @param {number} [length] Message length if known beforehand
             * @returns {ws.v1.MarkConversationReadAck} MarkConversationReadAck
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            MarkConversationReadAck.decode = function decode(reader, length, error, long) {
                if (!(reader instanceof $Reader))
                    reader = $Reader.create(reader);
                if (long === undefined)
                    long = 0;
                if (long > $Reader.recursionLimit)
                    throw Error("maximum nesting depth exceeded");
                let end, message;
                if (length === undefined)
                    end = reader.len;
                else {
                    end = reader.pos + length;
                    if (end > reader.len)
                        throw RangeError("index out of range");
                    length = reader.len;
                    reader.len = end;
                }
                message = new $root.ws.v1.MarkConversationReadAck();
                while (reader.pos < end) {
                    let tag = reader.uint32();
                    if (tag === error)
                        break;
                    switch (tag >>> 3) {
                    case 1: {
                            message.conversationId = reader.string();
                            break;
                        }
                    case 2: {
                            message.hasReadSeq = reader.int64();
                            break;
                        }
                    case 3: {
                            message.maxSeq = reader.int64();
                            break;
                        }
                    case 4: {
                            message.unreadCount = reader.int64();
                            break;
                        }
                    case 5: {
                            message.updated = reader.bool();
                            break;
                        }
                    default:
                        reader.skipType(tag & 7, long);
                        break;
                    }
                }
                if (length !== undefined) {
                    if (reader.pos !== end)
                        throw RangeError("index out of range");
                    reader.len = length;
                }
                return message;
            };

            /**
             * Gets the default type url for MarkConversationReadAck
             * @function getTypeUrl
             * @memberof ws.v1.MarkConversationReadAck
             * @static
             * @param {string} [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns {string} The default type url
             */
            MarkConversationReadAck.getTypeUrl = function getTypeUrl(typeUrlPrefix) {
                if (typeUrlPrefix === undefined) {
                    typeUrlPrefix = "type.googleapis.com";
                }
                return typeUrlPrefix + "/ws.v1.MarkConversationReadAck";
            };

            return MarkConversationReadAck;
        })();

        v1.ErrorEvent = (function() {

            /**
             * Properties of an ErrorEvent.
             * @memberof ws.v1
             * @interface IErrorEvent
             * @property {string|null} [requestId] ErrorEvent requestId
             * @property {string|null} [traceId] ErrorEvent traceId
             * @property {string|null} [code] ErrorEvent code
             * @property {string|null} [message] ErrorEvent message
             */

            /**
             * Constructs a new ErrorEvent.
             * @memberof ws.v1
             * @classdesc Represents an ErrorEvent.
             * @implements IErrorEvent
             * @constructor
             * @param {ws.v1.IErrorEvent=} [properties] Properties to set
             */
            function ErrorEvent(properties) {
                if (properties)
                    for (let keys = Object.keys(properties), i = 0; i < keys.length; ++i)
                        if (properties[keys[i]] != null && keys[i] !== "__proto__")
                            this[keys[i]] = properties[keys[i]];
            }

            /**
             * ErrorEvent requestId.
             * @member {string} requestId
             * @memberof ws.v1.ErrorEvent
             * @instance
             */
            ErrorEvent.prototype.requestId = "";

            /**
             * ErrorEvent traceId.
             * @member {string} traceId
             * @memberof ws.v1.ErrorEvent
             * @instance
             */
            ErrorEvent.prototype.traceId = "";

            /**
             * ErrorEvent code.
             * @member {string} code
             * @memberof ws.v1.ErrorEvent
             * @instance
             */
            ErrorEvent.prototype.code = "";

            /**
             * ErrorEvent message.
             * @member {string} message
             * @memberof ws.v1.ErrorEvent
             * @instance
             */
            ErrorEvent.prototype.message = "";

            /**
             * Creates a new ErrorEvent instance using the specified properties.
             * @function create
             * @memberof ws.v1.ErrorEvent
             * @static
             * @param {ws.v1.IErrorEvent=} [properties] Properties to set
             * @returns {ws.v1.ErrorEvent} ErrorEvent instance
             */
            ErrorEvent.create = function create(properties) {
                return new ErrorEvent(properties);
            };

            /**
             * Encodes the specified ErrorEvent message. Does not implicitly {@link ws.v1.ErrorEvent.verify|verify} messages.
             * @function encode
             * @memberof ws.v1.ErrorEvent
             * @static
             * @param {ws.v1.IErrorEvent} message ErrorEvent message or plain object to encode
             * @param {$protobuf.Writer} [writer] Writer to encode to
             * @returns {$protobuf.Writer} Writer
             */
            ErrorEvent.encode = function encode(message, writer, q) {
                if (!writer)
                    writer = $Writer.create();
                if (q === undefined)
                    q = 0;
                if (q > $util.recursionLimit)
                    throw Error("max depth exceeded");
                if (message.requestId != null && Object.hasOwnProperty.call(message, "requestId"))
                    writer.uint32(/* id 1, wireType 2 =*/10).string(message.requestId);
                if (message.traceId != null && Object.hasOwnProperty.call(message, "traceId"))
                    writer.uint32(/* id 2, wireType 2 =*/18).string(message.traceId);
                if (message.code != null && Object.hasOwnProperty.call(message, "code"))
                    writer.uint32(/* id 3, wireType 2 =*/26).string(message.code);
                if (message.message != null && Object.hasOwnProperty.call(message, "message"))
                    writer.uint32(/* id 4, wireType 2 =*/34).string(message.message);
                return writer;
            };

            /**
             * Decodes an ErrorEvent message from the specified reader or buffer.
             * @function decode
             * @memberof ws.v1.ErrorEvent
             * @static
             * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
             * @param {number} [length] Message length if known beforehand
             * @returns {ws.v1.ErrorEvent} ErrorEvent
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            ErrorEvent.decode = function decode(reader, length, error, long) {
                if (!(reader instanceof $Reader))
                    reader = $Reader.create(reader);
                if (long === undefined)
                    long = 0;
                if (long > $Reader.recursionLimit)
                    throw Error("maximum nesting depth exceeded");
                let end, message;
                if (length === undefined)
                    end = reader.len;
                else {
                    end = reader.pos + length;
                    if (end > reader.len)
                        throw RangeError("index out of range");
                    length = reader.len;
                    reader.len = end;
                }
                message = new $root.ws.v1.ErrorEvent();
                while (reader.pos < end) {
                    let tag = reader.uint32();
                    if (tag === error)
                        break;
                    switch (tag >>> 3) {
                    case 1: {
                            message.requestId = reader.string();
                            break;
                        }
                    case 2: {
                            message.traceId = reader.string();
                            break;
                        }
                    case 3: {
                            message.code = reader.string();
                            break;
                        }
                    case 4: {
                            message.message = reader.string();
                            break;
                        }
                    default:
                        reader.skipType(tag & 7, long);
                        break;
                    }
                }
                if (length !== undefined) {
                    if (reader.pos !== end)
                        throw RangeError("index out of range");
                    reader.len = length;
                }
                return message;
            };

            /**
             * Gets the default type url for ErrorEvent
             * @function getTypeUrl
             * @memberof ws.v1.ErrorEvent
             * @static
             * @param {string} [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns {string} The default type url
             */
            ErrorEvent.getTypeUrl = function getTypeUrl(typeUrlPrefix) {
                if (typeUrlPrefix === undefined) {
                    typeUrlPrefix = "type.googleapis.com";
                }
                return typeUrlPrefix + "/ws.v1.ErrorEvent";
            };

            return ErrorEvent;
        })();

        v1.RawEvent = (function() {

            /**
             * Properties of a RawEvent.
             * @memberof ws.v1
             * @interface IRawEvent
             * @property {string|null} [type] RawEvent type
             * @property {string|null} [dataJson] RawEvent dataJson
             */

            /**
             * Constructs a new RawEvent.
             * @memberof ws.v1
             * @classdesc Represents a RawEvent.
             * @implements IRawEvent
             * @constructor
             * @param {ws.v1.IRawEvent=} [properties] Properties to set
             */
            function RawEvent(properties) {
                if (properties)
                    for (let keys = Object.keys(properties), i = 0; i < keys.length; ++i)
                        if (properties[keys[i]] != null && keys[i] !== "__proto__")
                            this[keys[i]] = properties[keys[i]];
            }

            /**
             * RawEvent type.
             * @member {string} type
             * @memberof ws.v1.RawEvent
             * @instance
             */
            RawEvent.prototype.type = "";

            /**
             * RawEvent dataJson.
             * @member {string} dataJson
             * @memberof ws.v1.RawEvent
             * @instance
             */
            RawEvent.prototype.dataJson = "";

            /**
             * Creates a new RawEvent instance using the specified properties.
             * @function create
             * @memberof ws.v1.RawEvent
             * @static
             * @param {ws.v1.IRawEvent=} [properties] Properties to set
             * @returns {ws.v1.RawEvent} RawEvent instance
             */
            RawEvent.create = function create(properties) {
                return new RawEvent(properties);
            };

            /**
             * Encodes the specified RawEvent message. Does not implicitly {@link ws.v1.RawEvent.verify|verify} messages.
             * @function encode
             * @memberof ws.v1.RawEvent
             * @static
             * @param {ws.v1.IRawEvent} message RawEvent message or plain object to encode
             * @param {$protobuf.Writer} [writer] Writer to encode to
             * @returns {$protobuf.Writer} Writer
             */
            RawEvent.encode = function encode(message, writer, q) {
                if (!writer)
                    writer = $Writer.create();
                if (q === undefined)
                    q = 0;
                if (q > $util.recursionLimit)
                    throw Error("max depth exceeded");
                if (message.type != null && Object.hasOwnProperty.call(message, "type"))
                    writer.uint32(/* id 1, wireType 2 =*/10).string(message.type);
                if (message.dataJson != null && Object.hasOwnProperty.call(message, "dataJson"))
                    writer.uint32(/* id 2, wireType 2 =*/18).string(message.dataJson);
                return writer;
            };

            /**
             * Decodes a RawEvent message from the specified reader or buffer.
             * @function decode
             * @memberof ws.v1.RawEvent
             * @static
             * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
             * @param {number} [length] Message length if known beforehand
             * @returns {ws.v1.RawEvent} RawEvent
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            RawEvent.decode = function decode(reader, length, error, long) {
                if (!(reader instanceof $Reader))
                    reader = $Reader.create(reader);
                if (long === undefined)
                    long = 0;
                if (long > $Reader.recursionLimit)
                    throw Error("maximum nesting depth exceeded");
                let end, message;
                if (length === undefined)
                    end = reader.len;
                else {
                    end = reader.pos + length;
                    if (end > reader.len)
                        throw RangeError("index out of range");
                    length = reader.len;
                    reader.len = end;
                }
                message = new $root.ws.v1.RawEvent();
                while (reader.pos < end) {
                    let tag = reader.uint32();
                    if (tag === error)
                        break;
                    switch (tag >>> 3) {
                    case 1: {
                            message.type = reader.string();
                            break;
                        }
                    case 2: {
                            message.dataJson = reader.string();
                            break;
                        }
                    default:
                        reader.skipType(tag & 7, long);
                        break;
                    }
                }
                if (length !== undefined) {
                    if (reader.pos !== end)
                        throw RangeError("index out of range");
                    reader.len = length;
                }
                return message;
            };

            /**
             * Gets the default type url for RawEvent
             * @function getTypeUrl
             * @memberof ws.v1.RawEvent
             * @static
             * @param {string} [typeUrlPrefix] your custom typeUrlPrefix(default "type.googleapis.com")
             * @returns {string} The default type url
             */
            RawEvent.getTypeUrl = function getTypeUrl(typeUrlPrefix) {
                if (typeUrlPrefix === undefined) {
                    typeUrlPrefix = "type.googleapis.com";
                }
                return typeUrlPrefix + "/ws.v1.RawEvent";
            };

            return RawEvent;
        })();

        return v1;
    })();

    return ws;
})();

export { $root as default };
